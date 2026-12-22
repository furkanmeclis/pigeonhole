//go:build !windows

package media

import (
	"errors"
	"path/filepath"
	"syscall"
	"testing"
)

func TestOpen_RejectsFIFO(t *testing.T) {
	_, outbox := setup(t)
	if err := syscall.Mkfifo(filepath.Join(outbox, "fifo"), 0o600); err != nil {
		t.Fatal(err)
	}
	if f, _, err := Open(outbox, "fifo"); !errors.Is(err, ErrNotRegular) {
		if f != nil {
			f.Close()
		}
		t.Fatalf("fifo: %v", err)
	}
}
