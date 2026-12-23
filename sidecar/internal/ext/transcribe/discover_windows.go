//go:build windows

package transcribe

import (
	"os"
	"path/filepath"
	"strings"
)

const exeSuffix = ".exe"

// WhisperReleasesURL is where Windows builds of whisper-cli are published (whisper-bin-x64.zip).
const WhisperReleasesURL = "https://github.com/ggml-org/whisper.cpp/releases"

// defaultSearchDirs are the usual install locations of winget, Scoop and Chocolatey, plus a
// few places people unzip whisper.cpp and ffmpeg builds to. Evaluated on every discovery, so
// a tool installed while Pigeonhole runs is found on "Check again".
func defaultSearchDirs() []string {
	env := func(k string) string { return os.Getenv(k) }
	var dirs []string
	add := func(base string, parts ...string) {
		if base != "" && filepath.IsAbs(base) {
			dirs = append(dirs, filepath.Join(append([]string{base}, parts...)...))
		}
	}
	local, user, pd, pf := env("LOCALAPPDATA"), env("USERPROFILE"), env("ProgramData"), env("ProgramFiles")
	add(local, "Microsoft", "WinGet", "Links")
	// winget installs ffmpeg (Gyan.FFmpeg) as a portable package; Links only has a link to it
	// when symlinks were allowed.
	if local != "" && filepath.IsAbs(local) {
		m, _ := filepath.Glob(filepath.Join(local, "Microsoft", "WinGet", "Packages", "Gyan.FFmpeg*", "ffmpeg-*", "bin"))
		dirs = append(dirs, m...)
	}
	add(user, "scoop", "shims")
	add(pd, "chocolatey", "bin")
	add(pf, "ffmpeg", "bin")
	add(pf, "whisper.cpp")
	add(local, "Programs", "whisper.cpp")
	add(user, "whisper.cpp")
	return dirs
}

// There is no Homebrew on Windows.
func defaultBrewPaths() []string { return nil }

// installHint is the winget command for ffmpeg and, for whisper-cli (which no Windows package
// manager ships), the download page of the official builds.
func installHint(whisperMissing, ffmpegMissing bool) (command, whisperURL string) {
	if ffmpegMissing {
		command = "winget install Gyan.FFmpeg"
	}
	if whisperMissing {
		whisperURL = WhisperReleasesURL
	}
	return command, whisperURL
}

// executable: Windows has no execute bit; only .exe files are started.
func executable(path string, _ os.FileInfo) bool {
	return strings.EqualFold(filepath.Ext(path), ".exe")
}
