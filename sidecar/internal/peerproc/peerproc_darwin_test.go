//go:build darwin && cgo

package peerproc

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// trustOfCommand starts path (sleeping on stdin) and classifies its signature.
func trustOfCommand(t *testing.T, path string, args ...string) Trust {
	t.Helper()
	cmd := exec.Command(path, args...)
	stdin, _ := cmd.StdinPipe()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { stdin.Close(); _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	time.Sleep(200 * time.Millisecond)
	return trustOfPID(cmd.Process.Pid)
}

func TestTrust_AppleSystem(t *testing.T) {
	// /bin/cat waits on stdin; /usr/bin/true exits at once, so check it statically too.
	if got := trustOfCommand(t, "/bin/cat"); got != TrustAppleSystem {
		t.Fatalf("/bin/cat: %s", got)
	}
	if got := trustOfCommand(t, "/usr/bin/true"); got != TrustAppleSystem && got != TrustUnknown {
		t.Fatalf("/usr/bin/true: %s", got)
	}
}

// An ad-hoc signed copy of a binary is signed, but by no Apple-anchored identity.
func TestTrust_AdHocIsUntrusted(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "waiter")
	src, err := os.Open("/bin/cat")
	if err != nil {
		t.Fatal(err)
	}
	dst, err := os.OpenFile(bin, os.O_CREATE|os.O_WRONLY, 0o755)
	if err != nil {
		src.Close()
		t.Fatal(err)
	}
	if _, err := io.Copy(dst, src); err != nil {
		t.Fatal(err)
	}
	src.Close()
	dst.Close()
	if out, err := exec.Command("codesign", "--remove-signature", bin).CombinedOutput(); err != nil {
		t.Fatalf("remove signature: %v %s", err, out)
	}
	if out, err := exec.Command("codesign", "-f", "-s", "-", bin).CombinedOutput(); err != nil {
		t.Fatalf("ad-hoc sign: %v %s", err, out)
	}
	if got := trustOfCommand(t, bin); got != TrustUntrusted {
		t.Fatalf("ad-hoc: %s", got)
	}
}
