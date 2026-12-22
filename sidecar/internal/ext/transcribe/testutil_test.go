package transcribe

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

var ctx = context.Background()

// fake returns the absolute path of a test double in testdata.
func fake(t *testing.T, name string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the test doubles are shell scripts")
	}
	p, err := filepath.Abs(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// fakeHome makes a Pigeonhole-like home with a 0700 tmp dir.
func fakeHome(t *testing.T) string {
	t.Helper()
	h := t.TempDir()
	if err := os.MkdirAll(filepath.Join(h, "tmp"), 0o700); err != nil {
		t.Fatal(err)
	}
	return h
}

// fakeEnv writes settings for a test double (it sources $HOME/<tool>.env).
func fakeEnv(t *testing.T, home, tool, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(home, "fake-"+tool+".env"), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}
