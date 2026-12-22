// Package paths resolves the Pigeonhole data directory.
package paths

import (
	"fmt"
	"os"
	"path/filepath"
)

// Home returns the data directory: $PIGEONHOLE_HOME (must be absolute), else the platform
// default: ~/Library/Application Support/Pigeonhole on macOS, %LOCALAPPDATA%\Pigeonhole on
// Windows. It errors if that cannot be determined.
func Home() (string, error) {
	if h := os.Getenv("PIGEONHOLE_HOME"); h != "" {
		if !filepath.IsAbs(h) {
			return "", fmt.Errorf("PIGEONHOLE_HOME must be an absolute path, got %q", h)
		}
		return filepath.Clean(h), nil
	}
	return defaultHome()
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
