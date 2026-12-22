package store

import (
	"path/filepath"
	"runtime"
	"testing"
)

func TestFileURI(t *testing.T) {
	cases := map[string]string{
		"/tmp/x/app.db":             "file:///tmp/x/app.db",
		"/Users/a b/Library/app.db": "file:///Users/a%20b/Library/app.db",
		"/tmp/odd#name?.db":         "file:///tmp/odd%23name%3F.db",
	}
	if runtime.GOOS == "windows" {
		cases = map[string]string{
			`C:\Users\RUNNER~1\AppData\Local\Temp\app.db`:  "file:///C:/Users/RUNNER~1/AppData/Local/Temp/app.db",
			`C:\Users\a b\AppData\Local\Pigeonhole\app.db`: "file:///C:/Users/a%20b/AppData/Local/Pigeonhole/app.db",
		}
	}
	for in, want := range cases {
		if got := FileURI(in); got != want {
			t.Errorf("FileURI(%q) = %q, want %q", in, got, want)
		}
	}
	// Open works through it, wherever the temp directory is.
	db, err := Open(t.Context(), filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	db.Close()
}
