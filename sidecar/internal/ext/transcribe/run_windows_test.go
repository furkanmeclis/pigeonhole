//go:build windows

package transcribe

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// The shell-script test doubles do not run on Windows; these tests run the test binary
// itself as the child (TestHelperProcess), since Runner passes no environment through.

func helperArgs(mode ...string) []string {
	return append([]string{"-test.run=^TestHelperProcess$", "--"}, mode...)
}

func TestHelperProcess(t *testing.T) {
	i := 0
	for i < len(os.Args) && os.Args[i] != "--" {
		i++
	}
	if i >= len(os.Args)-1 {
		return // a normal test run
	}
	args := os.Args[i+1:]
	switch args[0] {
	case "env":
		for _, e := range os.Environ() {
			fmt.Println(e)
		}
		os.Exit(0)
	case "fail":
		fmt.Fprintln(os.Stderr, "boom")
		os.Exit(3)
	case "tree":
		self, _ := os.Executable()
		c := exec.Command(self, helperArgs("sleep")...)
		if err := c.Start(); err != nil {
			os.Exit(4)
		}
		_ = os.WriteFile(args[1], []byte(strconv.Itoa(c.Process.Pid)), 0o600)
		time.Sleep(time.Minute)
		os.Exit(0)
	case "sleep":
		time.Sleep(time.Minute)
		os.Exit(0)
	}
	os.Exit(2)
}

func self(t *testing.T) string {
	t.Helper()
	p, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestRunWindows_ExitError(t *testing.T) {
	_, _, err := Runner{Home: t.TempDir()}.Run(ctx, self(t), helperArgs("fail"), 30*time.Second)
	var ee *ExitError
	if !errors.As(err, &ee) || ee.Code != 3 || !strings.Contains(ee.Stderr, "boom") {
		t.Fatalf("err %v", err)
	}
}

func TestRunWindows_MinimalEnv(t *testing.T) {
	t.Setenv("PIGEONHOLE_CONTROL_TOKEN", "secret")
	home := t.TempDir()
	out, _, err := Runner{Home: home}.Run(ctx, self(t), helperArgs("env"), 30*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	env := map[string]string{}
	for _, l := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		k, v, _ := strings.Cut(strings.TrimRight(l, "\r"), "=")
		env[strings.ToUpper(k)] = v
	}
	if env["SYSTEMROOT"] == "" || env["HOME"] != home || env["LC_ALL"] != "C" {
		t.Fatalf("env %v", env)
	}
	for k := range env {
		if strings.HasPrefix(k, "PIGEONHOLE") || strings.Contains(k, "TOKEN") {
			t.Fatalf("leaked %s", k)
		}
	}
}

// A timeout kills the child and everything it started (the Job Object).
func TestRunWindows_TimeoutKillsTree(t *testing.T) {
	home := t.TempDir()
	pidFile := filepath.Join(home, "pid")
	_, _, err := Runner{Home: home}.Run(ctx, self(t), helperArgs("tree", pidFile), 5*time.Second)
	if !errors.Is(err, ErrTimeout) {
		t.Fatalf("want ErrTimeout, got %v", err)
	}
	b, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatalf("grandchild pid: %v", err)
	}
	pid, _ := strconv.Atoi(string(b))
	h, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return // already gone
	}
	defer windows.CloseHandle(h)
	if ev, _ := windows.WaitForSingleObject(h, 5000); ev != windows.WAIT_OBJECT_0 {
		t.Fatalf("grandchild %d still running", pid)
	}
}

func TestValidateBinary_Windows(t *testing.T) {
	if err := ValidateBinary(self(t)); err != nil {
		t.Fatalf("test binary: %v", err)
	}
	txt := filepath.Join(t.TempDir(), "whisper-cli.txt")
	_ = os.WriteFile(txt, []byte("x"), 0o600)
	if err := ValidateBinary(txt); err == nil {
		t.Fatal("non-.exe accepted")
	}
}

func TestInstallHint_Windows(t *testing.T) {
	if c, u := installHint(true, true); c != "winget install Gyan.FFmpeg" || u != WhisperReleasesURL {
		t.Fatalf("%q %q", c, u)
	}
	if c, u := installHint(false, false); c != "" || u != "" {
		t.Fatalf("%q %q", c, u)
	}
	if RAMBytes() == 0 {
		t.Fatal("RAMBytes = 0")
	}
}
