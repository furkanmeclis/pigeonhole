//go:build !windows

package clients

import (
	"fmt"
	"io/fs"
	"os"
	"syscall"
)

// ownedByUser refuses files owned by another user (root included).
func ownedByUser(_ string, fi fs.FileInfo) error {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return nil
	}
	if int(st.Uid) != os.Getuid() {
		return fmt.Errorf("owned by another user (uid %d)", st.Uid)
	}
	return nil
}
