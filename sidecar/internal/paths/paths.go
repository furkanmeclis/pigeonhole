// Package paths resolves the Pigeonhole data directory.
package paths

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// Home returns the data directory: $PIGEONHOLE_HOME (must be absolute), else
// ~/Library/Application Support/Pigeonhole. It errors if the home directory
// cannot be determined.
func Home() (string, error) {
	if h := os.Getenv("PIGEONHOLE_HOME"); h != "" {
		if !filepath.IsAbs(h) {
			return "", fmt.Errorf("PIGEONHOLE_HOME must be an absolute path, got %q", h)
		}
		return filepath.Clean(h), nil
	}
	u, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("cannot determine home directory: %w", err)
	}
	if u == "" || !filepath.IsAbs(u) {
		return "", errors.New("cannot determine home directory")
	}
	return filepath.Join(u, "Library", "Application Support", "Pigeonhole"), nil
}

// Ensure creates Home (0700) plus media/, outbox/, backups/ (0700).
func Ensure() error {
	h, err := Home()
	if err != nil {
		return err
	}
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
