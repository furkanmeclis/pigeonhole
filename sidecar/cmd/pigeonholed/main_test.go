package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/furkanmeclis/pigeonhole/sidecar/internal/store"
)

// An older build started on newer data exits with its own code and names the version, so the
// shell can explain it instead of restarting the service forever.
func TestServe_NewerData(t *testing.T) {
	home := t.TempDir()
	t.Setenv("PIGEONHOLE_HOME", home)
	t.Setenv("PIGEONHOLE_CONTROL_TOKEN", strings.Repeat("t", 40))
	ctx := context.Background()
	db, err := store.Open(ctx, filepath.Join(home, "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.SaveAppVersion(ctx, "0.0.9"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.W.Exec(`UPDATE schema_version SET version=999`); err != nil {
		t.Fatal(err)
	}
	db.Close()

	out := filepath.Join(t.TempDir(), "stdout")
	f, err := os.Create(out)
	if err != nil {
		t.Fatal(err)
	}
	stdout := os.Stdout
	os.Stdout = f
	code := serve(ctx, nil)
	os.Stdout = stdout
	f.Close()
	if code != 4 {
		t.Fatalf("exit code %d, want 4", code)
	}
	b, _ := os.ReadFile(out)
	if got := strings.TrimSpace(string(b)); got != `{"ready":false,"error":"newer_data","app_version":"0.0.9"}` {
		t.Fatalf("stdout %q", got)
	}
}

func TestWatchStdinStopsOnEOF(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	stopped := make(chan struct{})
	go watchStdin(r, func() { close(stopped) })

	if _, err := w.Write([]byte("ignored input\n")); err != nil {
		t.Fatal(err)
	}
	select {
	case <-stopped:
		t.Fatal("stopped before EOF")
	case <-time.After(50 * time.Millisecond):
	}
	w.Close() // parent died: write end closed
	select {
	case <-stopped:
	case <-time.After(2 * time.Second):
		t.Fatal("not stopped after EOF")
	}
}
