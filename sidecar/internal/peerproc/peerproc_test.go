package peerproc

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestAppBundle(t *testing.T) {
	for in, want := range map[string]string{
		"/Applications/Claude.app/Contents/MacOS/Claude":                                              "/Applications/Claude.app",
		"/Applications/Claude.app/Contents/Frameworks/Claude Helper.app/Contents/MacOS/Claude Helper": "/Applications/Claude.app",
		"/opt/homebrew/bin/codex": "",
	} {
		if got := appBundle(in); got != want {
			t.Errorf("%s: %q", in, got)
		}
	}
}

// The test process connects to its own server: the peer is this test binary.
func TestFromRequest_Self(t *testing.T) {
	var got Info
	var gerr error
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got, gerr = FromRequest(r)
	}))
	defer srv.Close()
	resp, err := http.Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if runtime.GOOS != "darwin" {
		if gerr == nil {
			t.Fatal("expected unknown off macOS")
		}
		return
	}
	if gerr != nil {
		t.Fatalf("identify self: %v", gerr)
	}
	exe, _ := os.Executable()
	exe, _ = filepath.EvalSymlinks(exe)
	if got.PID != os.Getpid() || got.Path != exe {
		t.Fatalf("got %+v, want pid %d path %s", got, os.Getpid(), exe)
	}
}

func TestFromRequest_NonLoopback(t *testing.T) {
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = "192.0.2.1:1234"
	if _, err := FromRequest(r); err == nil {
		t.Fatal("non-loopback identified")
	}
}
