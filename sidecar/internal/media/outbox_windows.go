//go:build windows

package media

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

// hardLinked is checked on the open handle instead (verifyFDPath): os.Stat does not report
// the link count on Windows.
func hardLinked(os.FileInfo) bool { return false }

// openNoFollow opens p read-only without following a final-component symlink or junction
// (FILE_FLAG_OPEN_REPARSE_POINT: a reparse point is opened itself and then refused, as
// O_NOFOLLOW does on Unix). Other processes may read the file meanwhile but not write or
// delete it.
func openNoFollow(p string) (*os.File, error) {
	name, err := windows.UTF16PtrFromString(p)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(name, windows.GENERIC_READ, windows.FILE_SHARE_READ, nil,
		windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: p, Err: err}
	}
	// Like O_NOFOLLOW: a symlink or junction is refused here, not followed.
	var fi windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(h, &fi); err != nil {
		windows.CloseHandle(h)
		return nil, &os.PathError{Op: "open", Path: p, Err: err}
	}
	if fi.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		windows.CloseHandle(h)
		return nil, &os.PathError{Op: "open", Path: p, Err: windows.ERROR_CANT_ACCESS_FILE}
	}
	return os.NewFile(uintptr(h), p), nil
}

// GetFinalPathNameByHandle flags.
const (
	fileNameNormalized = 0x0
	volumeNameDOS      = 0x0
)

// finalPath is the normalized path the handle refers to, without the \\?\ prefix.
func finalPath(h windows.Handle) (string, error) {
	buf := make([]uint16, windows.MAX_LONG_PATH)
	n, err := windows.GetFinalPathNameByHandle(h, &buf[0], uint32(len(buf)), fileNameNormalized|volumeNameDOS)
	if err != nil {
		return "", err
	}
	if int(n) >= len(buf) {
		return "", fmt.Errorf("path too long")
	}
	p := windows.UTF16ToString(buf[:n])
	switch {
	case strings.HasPrefix(p, `\\?\UNC\`):
		p = `\\` + p[len(`\\?\UNC\`):]
	case strings.HasPrefix(p, `\\?\`):
		p = p[len(`\\?\`):]
	}
	return filepath.Clean(p), nil
}

// verifyFDPath checks the open handle: a regular file (not a reparse point or directory)
// with a single link, whose final path, as the kernel reports it, is strictly inside the
// outbox's final path.
func verifyFDPath(f *os.File, outboxDir string) error {
	h := windows.Handle(f.Fd())
	var fi windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(h, &fi); err != nil {
		return fmt.Errorf("media: file information: %w", err)
	}
	if fi.FileAttributes&(windows.FILE_ATTRIBUTE_REPARSE_POINT|windows.FILE_ATTRIBUTE_DIRECTORY|windows.FILE_ATTRIBUTE_DEVICE) != 0 {
		return ErrNotRegular
	}
	if fi.NumberOfLinks > 1 {
		return ErrHardLink
	}
	outboxAbs, err := filepath.Abs(outboxDir)
	if err != nil {
		return ErrOutsideOutbox
	}
	name, err := windows.UTF16PtrFromString(outboxAbs)
	if err != nil {
		return ErrOutsideOutbox
	}
	dh, err := windows.CreateFile(name, 0, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil,
		windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return ErrOutsideOutbox
	}
	outboxReal, err := finalPath(dh)
	windows.CloseHandle(dh)
	if err != nil {
		return ErrOutsideOutbox
	}
	p, err := finalPath(h)
	if err != nil {
		return fmt.Errorf("media: final path: %w", err)
	}
	prefix := outboxReal + string(os.PathSeparator)
	// NTFS paths compare case-insensitively.
	if len(p) <= len(prefix) || !strings.EqualFold(p[:len(prefix)], prefix) {
		return ErrOutsideOutbox
	}
	return nil
}
