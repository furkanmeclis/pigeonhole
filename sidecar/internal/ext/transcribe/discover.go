package transcribe

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// Tool is one external program found (or not) on this computer.
type Tool struct {
	Name    string `json:"name"`
	Path    string `json:"path"`
	Version string `json:"version"`
	Found   bool   `json:"found"`
}

// Discovery is the result of looking for whisper-cli, ffmpeg and Homebrew.
// InstallCommand is empty when no missing tool can be installed with one command (on macOS:
// both tools were found). WhisperURL is where to download whisper-cli where no package
// manager has it (Windows), empty otherwise.
type Discovery struct {
	Whisper        Tool   `json:"whisper"`
	FFmpeg         Tool   `json:"ffmpeg"`
	Brew           bool   `json:"brew"`
	InstallCommand string `json:"install_command"`
	WhisperURL     string `json:"whisper_url,omitempty"`
}

// Search locations; package variables so tests can replace them.
var (
	searchDirs = defaultSearchDirs
	brewPaths  = defaultBrewPaths()
	lookPath   = exec.LookPath
)

const probeTimeout = 10 * time.Second

// Discover finds whisper-cli and ffmpeg. For each, the order is: the configured path, then
// the platform's usual install directories (macOS: /opt/homebrew/bin, /usr/local/bin; Windows:
// see discover_windows.go), then PATH. A candidate counts only if it is a valid
// executable and its version probe answers like the real tool.
func Discover(ctx context.Context, r Runner, whisperPath, ffmpegPath string) Discovery {
	d := Discovery{
		Whisper: find(ctx, r, "whisper-cli", whisperPath, probeWhisper),
		FFmpeg:  find(ctx, r, "ffmpeg", ffmpegPath, probeFFmpeg),
	}
	for _, b := range brewPaths {
		if fi, err := os.Stat(b); err == nil && fi.Mode().IsRegular() {
			d.Brew = true
			break
		}
	}
	d.InstallCommand, d.WhisperURL = installHint(!d.Whisper.Found, !d.FFmpeg.Found)
	return d
}

type probe func(ctx context.Context, r Runner, path string) (version string, ok bool)

func find(ctx context.Context, r Runner, name, configured string, p probe) Tool {
	var cands []string
	if configured != "" {
		cands = append(cands, configured)
	}
	for _, d := range searchDirs() {
		cands = append(cands, filepath.Join(d, name+exeSuffix))
	}
	if lp, err := lookPath(name); err == nil {
		if abs, err := filepath.Abs(lp); err == nil {
			cands = append(cands, abs)
		}
	}
	seen := map[string]bool{}
	for _, c := range cands {
		if seen[c] || ValidateBinary(c) != nil {
			continue
		}
		seen[c] = true
		if v, ok := p(ctx, r, c); ok {
			return Tool{Name: name, Path: c, Version: v, Found: true}
		}
	}
	return Tool{Name: name}
}

func probeOutput(ctx context.Context, r Runner, path string, args ...string) ([]byte, bool) {
	out, errb, err := r.Run(ctx, path, args, probeTimeout)
	var ee *ExitError
	if err != nil && !errors.As(err, &ee) {
		return nil, false
	}
	return append(out, errb...), true
}

func probeFFmpeg(ctx context.Context, r Runner, path string) (string, bool) {
	out, ok := probeOutput(ctx, r, path, "-version")
	if !ok {
		return "", false
	}
	line, _, _ := bytes.Cut(out, []byte("\n"))
	f := strings.Fields(string(line))
	if len(f) < 3 || f[0] != "ffmpeg" || f[1] != "version" {
		return "", false
	}
	return f[2], true
}

// whisper-cli has no stable version flag: it counts as found when its help mentions --model.
func probeWhisper(ctx context.Context, r Runner, path string) (string, bool) {
	out, ok := probeOutput(ctx, r, path, "-h")
	return "", ok && bytes.Contains(out, []byte("--model"))
}

// ValidateBinary checks that path is absolute and resolves (through symlinks) to a regular
// file that its owner may execute (on Windows: an .exe file).
func ValidateBinary(path string) error {
	if !filepath.IsAbs(path) {
		return fmt.Errorf("path must be absolute")
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return fmt.Errorf("not found")
	}
	fi, err := os.Stat(resolved)
	if err != nil {
		return fmt.Errorf("not found")
	}
	if fi.IsDir() {
		return fmt.Errorf("is a directory")
	}
	if !fi.Mode().IsRegular() {
		return fmt.Errorf("not a regular file")
	}
	if !executable(resolved, fi) {
		return fmt.Errorf("not executable")
	}
	return nil
}
