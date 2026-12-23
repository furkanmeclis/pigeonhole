//go:build !darwin && !windows

package media

import "os"

func verifyFDPath(f *os.File, outboxDir string) error { return nil }
