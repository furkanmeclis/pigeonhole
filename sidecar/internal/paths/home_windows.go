//go:build windows

package paths

import (
	"errors"
	"os"
	"path/filepath"
)

// defaultHome is %LOCALAPPDATA%\Pigeonhole: per user, never roams with a domain profile.
// The Tauri shell resolves the same directory (app/src-tauri/src/sidecar.rs).
func defaultHome() (string, error) {
	d := os.Getenv("LOCALAPPDATA")
	if d == "" || !filepath.IsAbs(d) {
		return "", errors.New("cannot determine the local application data directory (LOCALAPPDATA)")
	}
	return filepath.Join(d, "Pigeonhole"), nil
}
