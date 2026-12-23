//go:build darwin

package transcribe

import "golang.org/x/sys/unix"

// RAMBytes is the Mac's physical memory (hw.memsize), 0 if unknown.
func RAMBytes() uint64 {
	n, err := unix.SysctlUint64("hw.memsize")
	if err != nil {
		return 0
	}
	return n
}
