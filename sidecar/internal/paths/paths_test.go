package paths

import (
	"os"
	"path/filepath"
	"testing"
)

func TestEnsure(t *testing.T) {
	h := filepath.Join(t.TempDir(), "home")
	t.Setenv("WAGATE_HOME", h)
	if Home() != h {
		t.Fatal("Home ignores WAGATE_HOME")
	}
	if err := Ensure(); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{h, filepath.Join(h, "media"), filepath.Join(h, "outbox"), filepath.Join(h, "backups")} {
		fi, err := os.Stat(d)
		if err != nil || !fi.IsDir() || fi.Mode().Perm() != 0o700 {
			t.Fatalf("%s: %v %v", d, fi, err)
		}
	}
}
