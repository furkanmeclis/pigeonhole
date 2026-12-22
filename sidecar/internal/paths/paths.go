// Package paths resolves the WA Gate data directory.
package paths

import (
	"os"
	"path/filepath"
)

// Home returns the data directory: $WAGATE_HOME, else ~/Library/Application Support/WA Gate.
func Home() string {
	if h := os.Getenv("WAGATE_HOME"); h != "" {
		return h
	}
	u, err := os.UserHomeDir()
	if err != nil {
		u = "."
	}
	return filepath.Join(u, "Library", "Application Support", "WA Gate")
}

// Ensure creates Home (0700) plus media/, outbox/, backups/ (0700).
func Ensure() error {
	h := Home()
	for _, d := range []string{h, filepath.Join(h, "media"), filepath.Join(h, "outbox"), filepath.Join(h, "backups")} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return err
		}
		if err := os.Chmod(d, 0o700); err != nil {
			return err
		}
	}
	return nil
}
