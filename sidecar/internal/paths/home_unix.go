//go:build !windows

package paths

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

func defaultHome() (string, error) {
	u, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("cannot determine home directory: %w", err)
	}
	if u == "" || !filepath.IsAbs(u) {
		return "", errors.New("cannot determine home directory")
	}
	return filepath.Join(u, "Library", "Application Support", "Pigeonhole"), nil
}
