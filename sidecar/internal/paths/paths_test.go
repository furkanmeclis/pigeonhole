package paths

import (
	"os"
	"path/filepath"
	"testing"
)

func TestEnsure(t *testing.T) {
	h := filepath.Join(t.TempDir(), "home")
	t.Setenv("WAGATE_HOME", h)
	got, err := Home()
	if err != nil || got != h {
		t.Fatalf("Home=%q err=%v", got, err)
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

func TestHome_RelativeRejected(t *testing.T) {
	t.Setenv("WAGATE_HOME", "relative/dir")
	if _, err := Home(); err == nil {
		t.Fatal("relative WAGATE_HOME must be rejected")
	}
	if err := Ensure(); err == nil {
		t.Fatal("Ensure must fail for relative WAGATE_HOME")
	}
}

func TestHome_NoHomeDir(t *testing.T) {
	t.Setenv("WAGATE_HOME", "")
	t.Setenv("HOME", "")
	if _, err := Home(); err == nil {
		t.Fatal("must error when home dir unknown")
	}
}
