package transcribe

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

var ctx = context.Background()

func TestRun_FixedArgvNoShell(t *testing.T) {
	r := Runner{Home: fakeHome(t)}
	out, _, err := r.Run(ctx, fake(t, "fake-echo"), []string{"args", "a b; rm -rf x", "$(id)"}, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Split(strings.TrimRight(string(out), "\n"), "\n"); len(got) != 2 || got[0] != "a b; rm -rf x" || got[1] != "$(id)" {
		t.Fatalf("argv mangled: %q", out)
	}
}

func processGone(pid int) bool {
	if err := syscall.Kill(pid, 0); errors.Is(err, syscall.ESRCH) {
		return true
	}
	if runtime.GOOS == "linux" { // a killed orphan may linger as a zombie until reaped
		b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
		if err != nil {
			return true
		}
		if i := strings.LastIndexByte(string(b), ')'); i > 0 && len(b) > i+2 && b[i+2] == 'Z' {
			return true
		}
	}
	return false
}

func TestRun_TimeoutKillsGroup(t *testing.T) {
	home := fakeHome(t)
	r := Runner{Home: home}
	pidFile := filepath.Join(home, "pid")
	start := time.Now()
	_, _, err := r.Run(ctx, fake(t, "fake-echo"), []string{"sleep", pidFile}, 300*time.Millisecond)
	if !errors.Is(err, ErrTimeout) {
		t.Fatalf("want ErrTimeout, got %v", err)
	}
	if d := time.Since(start); d > 3*time.Second {
		t.Fatalf("took %v", d)
	}
	b, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatal(err)
	}
	pid, _ := strconv.Atoi(strings.TrimSpace(string(b)))
	if pid <= 0 {
		t.Fatalf("pid %q", b)
	}
	deadline := time.Now().Add(2 * time.Second)
	for !processGone(pid) {
		if time.Now().After(deadline) {
			t.Fatalf("grandchild %d still alive", pid)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestRun_CancelReturnsCtxErr(t *testing.T) {
	home := fakeHome(t)
	c, cancel := context.WithCancel(ctx)
	time.AfterFunc(200*time.Millisecond, cancel)
	_, _, err := Runner{Home: home}.Run(c, fake(t, "fake-echo"), []string{"sleep", filepath.Join(home, "pid")}, 10*time.Second)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("want context.Canceled, got %v", err)
	}
}

func TestRun_OutputCapped(t *testing.T) {
	out, errb, err := Runner{Home: fakeHome(t)}.Run(ctx, fake(t, "fake-echo"), []string{"flood"}, 20*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 1<<20 || len(errb) != 1<<20 {
		t.Fatalf("stdout %d stderr %d", len(out), len(errb))
	}
}

func TestRun_MinimalEnv(t *testing.T) {
	t.Setenv("PIGEONHOLE_TOKEN", "secret")
	t.Setenv("PIGEONHOLE_CONTROL_TOKEN", "secret")
	home := fakeHome(t)
	out, _, err := Runner{Home: home}.Run(ctx, fake(t, "fake-echo"), []string{"env"}, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	env := map[string]string{}
	for _, l := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		k, v, _ := strings.Cut(l, "=")
		env[k] = v
	}
	if env["PATH"] != "/usr/bin:/bin" || env["LC_ALL"] != "C" || env["HOME"] != home {
		t.Fatalf("env %v", env)
	}
	for k := range env {
		if strings.HasPrefix(k, "PIGEONHOLE") || strings.Contains(strings.ToUpper(k), "TOKEN") {
			t.Fatalf("leaked %s", k)
		}
	}
}

func TestRun_ExitError(t *testing.T) {
	_, _, err := Runner{Home: fakeHome(t)}.Run(ctx, fake(t, "fake-echo"), []string{"fail"}, 5*time.Second)
	var ee *ExitError
	if !errors.As(err, &ee) || ee.Code != 3 || !strings.Contains(ee.Stderr, "boom") {
		t.Fatalf("err %v", err)
	}
}
