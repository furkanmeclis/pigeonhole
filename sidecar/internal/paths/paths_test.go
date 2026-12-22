package paths

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestEnsure(t *testing.T) {
	h := filepath.Join(t.TempDir(), "home")
	t.Setenv("PIGEONHOLE_HOME", h)
	got, err := Home()
	if err != nil || got != h {
		t.Fatalf("Home=%q err=%v", got, err)
	}
	if err := Ensure(); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{h, filepath.Join(h, "media"), filepath.Join(h, "outbox"), filepath.Join(h, "backups")} {
		fi, err := os.Stat(d)
		if err != nil || !fi.IsDir() || (runtime.GOOS != "windows" && fi.Mode().Perm() != 0o700) {
			t.Fatalf("%s: %v %v", d, fi, err)
		}
	}
}

func TestHome_RelativeRejected(t *testing.T) {
	t.Setenv("PIGEONHOLE_HOME", "relative/dir")
	if _, err := Home(); err == nil {
		t.Fatal("relative PIGEONHOLE_HOME must be rejected")
	}
	if err := Ensure(); err == nil {
		t.Fatal("Ensure must fail for relative PIGEONHOLE_HOME")
	}
}

func TestHome_NoHomeDir(t *testing.T) {
	t.Setenv("PIGEONHOLE_HOME", "")
	t.Setenv("HOME", "")
	t.Setenv("LOCALAPPDATA", "") // Windows
	if _, err := Home(); err == nil {
		t.Fatal("must error when home dir unknown")
	}
}

func TestHome_Default(t *testing.T) {
	t.Setenv("PIGEONHOLE_HOME", "")
	base := t.TempDir()
	want := filepath.Join(base, "Library", "Application Support", "Pigeonhole")
	if runtime.GOOS == "windows" {
		t.Setenv("LOCALAPPDATA", base)
		want = filepath.Join(base, "Pigeonhole")
	} else {
		t.Setenv("HOME", base)
	}
	if got, err := Home(); err != nil || got != want {
		t.Fatalf("Home=%q err=%v, want %q", got, err, want)
	}
}
