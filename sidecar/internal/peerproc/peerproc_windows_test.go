//go:build windows

package peerproc

import (
	"os"
	"path/filepath"
	"testing"
)

func checkSelfWindows(t *testing.T, got Info, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("identify self: %v", err)
	}
	exe, _ := os.Executable()
	a, err1 := os.Stat(exe)
	b, err2 := os.Stat(got.Path)
	if got.PID != os.Getpid() || err1 != nil || err2 != nil || !os.SameFile(a, b) {
		t.Fatalf("got %+v, want pid %d path %s", got, os.Getpid(), exe)
	}
	// go test binaries are not Authenticode-signed.
	if got.Trust != TrustUnsigned || got.Signer != "" || got.GenericTool {
		t.Fatalf("trust %+v", got)
	}
}

// cmd.exe is catalog-signed by Microsoft Windows: part of Windows, and a generic tool.
func TestTrust_WindowsSystem(t *testing.T) {
	cmd := filepath.Join(systemRoot(), "System32", "cmd.exe")
	tr, signer := trustOfPath(cmd)
	t.Logf("%s: %s %q (raw %+v)", cmd, tr, signer, checkSignature(cmd))
	if tr != TrustOSSystem || !genericFor(cmd, tr) {
		t.Fatalf("%s: %s", cmd, tr)
	}
	// notepad.exe: catalog- or embedded-signed, depending on the Windows build.
	np := filepath.Join(systemRoot(), "System32", "notepad.exe")
	if _, err := os.Stat(np); err == nil {
		tr, signer := trustOfPath(np)
		t.Logf("%s: %s %q", np, tr, signer)
		if tr != TrustOSSystem {
			t.Errorf("%s: %s", np, tr)
		}
	}
}

// Third-party signed programs the runner has, when present: a verified publisher with a name.
func TestTrust_VerifiedPublisher(t *testing.T) {
	seen := 0
	for _, p := range []string{
		`C:\Program Files\Git\cmd\git.exe`,
		`C:\Program Files\PowerShell\7\pwsh.exe`,
		`C:\Program Files\Mozilla Firefox\firefox.exe`,
		`C:\Program Files\Google\Chrome\Application\chrome.exe`,
	} {
		if _, err := os.Stat(p); err != nil {
			continue
		}
		seen++
		tr, signer := trustOfPath(p)
		t.Logf("%s: %s %q", p, tr, signer)
		if tr != TrustVerifiedPublisher || signer == "" {
			t.Errorf("%s: %s %q", p, tr, signer)
		}
	}
	if seen == 0 {
		t.Skip("no known signed program installed")
	}
}

func TestTrust_UnsignedCopy(t *testing.T) {
	exe, _ := os.Executable()
	if tr, _ := trustOfPath(exe); tr != TrustUnsigned {
		t.Fatalf("test binary: %s", tr)
	}
	if tr, _ := trustOfPath(filepath.Join(t.TempDir(), "missing.exe")); tr != TrustUnknown {
		t.Fatalf("missing file: %s", tr)
	}
}
