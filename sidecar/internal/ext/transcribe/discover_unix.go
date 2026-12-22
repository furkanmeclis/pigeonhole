//go:build !windows

package transcribe

import (
	"os"
	"strings"
)

const exeSuffix = ""

func defaultSearchDirs() []string { return []string{"/opt/homebrew/bin", "/usr/local/bin"} }

func defaultBrewPaths() []string {
	return []string{"/opt/homebrew/bin/brew", "/usr/local/bin/brew"}
}

// installHint is the Homebrew command that installs the missing tools.
func installHint(whisperMissing, ffmpegMissing bool) (command, whisperURL string) {
	var missing []string
	if whisperMissing {
		missing = append(missing, "whisper-cpp")
	}
	if ffmpegMissing {
		missing = append(missing, "ffmpeg")
	}
	if len(missing) > 0 {
		command = "brew install " + strings.Join(missing, " ")
	}
	return command, ""
}

func executable(_ string, fi os.FileInfo) bool { return fi.Mode().Perm()&0o100 != 0 }
