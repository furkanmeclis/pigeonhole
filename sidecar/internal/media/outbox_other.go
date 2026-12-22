//go:build !darwin

package media

import "os"

func verifyFDPath(f *os.File, outboxDir string) error { return nil }
