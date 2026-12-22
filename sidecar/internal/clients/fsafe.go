package clients

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"
)

// KeepBackups is how many backups of a config file are kept.
const KeepBackups = 3

// BackupInfix separates a config file's name from the backup's timestamp.
const BackupInfix = ".pigeonhole-backup-"

// ErrUnsafe means the config file is not one Pigeonhole will rewrite (a link, not a regular
// file, or owned by someone else).
var ErrUnsafe = errors.New("unsafe config file")

// checkFile returns the file's mode (0 when it does not exist yet), or ErrUnsafe.
func checkFile(path string) (fs.FileMode, bool, error) {
	fi, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	if fi.Mode()&fs.ModeSymlink != 0 {
		return 0, true, fmt.Errorf("%w: %s is a link; Pigeonhole does not edit files through links. Use the manual setup instead", ErrUnsafe, path)
	}
	if !fi.Mode().IsRegular() {
		return 0, true, fmt.Errorf("%w: %s is not a regular file", ErrUnsafe, path)
	}
	if err := ownedByUser(path, fi); err != nil {
		return 0, true, fmt.Errorf("%w: %s: %v", ErrUnsafe, path, err)
	}
	return fi.Mode().Perm(), true, nil
}

// readConfig reads the file after checking it (nil, false when it does not exist).
func readConfig(path string) ([]byte, fs.FileMode, bool, error) {
	mode, exists, err := checkFile(path)
	if err != nil || !exists {
		return nil, 0, exists, err
	}
	b, err := os.ReadFile(path)
	return b, mode, true, err
}

// backup copies path to path.pigeonhole-backup-<timestamp> (0600) and keeps the newest
// KeepBackups. It returns the backup's path.
func backup(path string, data []byte, now time.Time) (string, error) {
	name := path + BackupInfix + now.UTC().Format("20060102T150405.000000000Z")
	if err := writeAtomic(name, data, 0o600, nil); err != nil {
		return "", err
	}
	old, err := filepath.Glob(globEscape(path) + BackupInfix + "*")
	if err != nil {
		return name, nil
	}
	sort.Strings(old) // the timestamp sorts by time
	for len(old) > KeepBackups {
		_ = os.Remove(old[0])
		old = old[1:]
	}
	return name, nil
}

func globEscape(p string) string {
	r := strings.NewReplacer("*", `\*`, "?", `\?`, "[", `\[`)
	if os.PathSeparator == '\\' {
		// Backslash is the separator on Windows and not an escape for filepath.Match.
		r = strings.NewReplacer("*", "[*]", "?", "[?]", "[", "[[]")
	}
	return r.Replace(p)
}

// writeAtomic writes data to a temporary file next to path and renames it over path. check
// (optional) runs just before the rename; an error from it cancels the write.
func writeAtomic(path string, data []byte, mode fs.FileMode, check func() error) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".pigeonhole-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name) // no-op after the rename
	if err := tmp.Chmod(mode); err != nil && !isWindows() {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if check != nil {
		if err := check(); err != nil {
			return err
		}
	}
	return os.Rename(name, path)
}

// errChanged: the file changed between reading and writing it.
var errChanged = errors.New("the file changed while Pigeonhole was editing it; try again")

func isWindows() bool { return runtime.GOOS == "windows" }
