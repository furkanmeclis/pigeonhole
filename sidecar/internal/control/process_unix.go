//go:build !windows

package control

import (
	"errors"
	"syscall"
)

// processExists reports whether pid names a live process (true if unsure).
func processExists(pid int) bool {
	return !errors.Is(syscall.Kill(pid, 0), syscall.ESRCH)
}
