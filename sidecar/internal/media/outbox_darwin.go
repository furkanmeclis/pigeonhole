package media

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"
)

const fGetPath = 50 // F_GETPATH

// verifyFDPath asks the kernel for the real path of the open descriptor and
// re-checks it is strictly inside the outbox.
func verifyFDPath(f *os.File, outboxDir string) error {
	outboxAbs, err := filepath.Abs(outboxDir)
	if err != nil {
		return ErrOutsideOutbox
	}
	outboxReal, err := filepath.EvalSymlinks(outboxAbs)
	if err != nil {
		return ErrOutsideOutbox
	}
	buf := make([]byte, 1024) // MAXPATHLEN
	_, _, errno := syscall.Syscall(syscall.SYS_FCNTL, f.Fd(), fGetPath, uintptr(unsafe.Pointer(&buf[0])))
	if errno != 0 {
		return fmt.Errorf("media: F_GETPATH: %w", errno)
	}
	n := 0
	for n < len(buf) && buf[n] != 0 {
		n++
	}
	p := filepath.Clean(string(buf[:n]))
	if !strings.HasPrefix(p, filepath.Clean(outboxReal)+string(os.PathSeparator)) {
		return ErrOutsideOutbox
	}
	return nil
}
