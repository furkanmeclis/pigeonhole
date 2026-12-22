package app

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"github.com/furkanmeclis/pigeonhole/sidecar/internal/control"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/limits"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/store"
)

func openDB(t *testing.T) *store.DB {
	t.Helper()
	db, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func freePort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p := l.Addr().(*net.TCPAddr).Port
	l.Close()
	return p
}

func TestApp_PortFallback(t *testing.T) {
	ctx := context.Background()
	db := openDB(t)
	busy, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	bp := busy.Addr().(*net.TCPAddr).Port
	if err := db.SetSetting(ctx, "mcp_port", strconv.Itoa(bp)); err != nil {
		t.Fatal(err)
	}
	l, port, err := ListenPreferred(ctx, db, "mcp_port", 1)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if port == bp || port < bp || port > bp+20 {
		t.Fatalf("port %d, busy %d", port, bp)
	}
	if v, _, _ := db.GetSetting(ctx, "mcp_port"); v != strconv.Itoa(port) {
		t.Fatalf("persisted %q want %d", v, port)
	}
	if h, _, _ := net.SplitHostPort(l.Addr().String()); h != "127.0.0.1" {
		t.Fatalf("not loopback: %s", l.Addr())
	}
	// unset setting -> default is tried first
	def := freePort(t)
	l2, p2, err := ListenPreferred(ctx, db, "control_port", def)
	if err != nil {
		t.Fatal(err)
	}
	l2.Close()
	if p2 != def {
		t.Fatalf("default port %d not used (got %d)", def, p2)
	}
}

func TestApp_BackupRotationKeeps5(t *testing.T) {
	dir := t.TempDir()
	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	var names []string
	for i := 0; i < 8; i++ {
		n := fmt.Sprintf("app-202612%02dT000000Z.db", i+1)
		p := filepath.Join(dir, n)
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		mt := base.Add(time.Duration(i) * time.Hour)
		if err := os.Chtimes(p, mt, mt); err != nil {
			t.Fatal(err)
		}
		names = append(names, n)
	}
	if err := os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := RotateBackups(dir, 5); err != nil {
		t.Fatal(err)
	}
	for i, n := range names {
		_, err := os.Stat(filepath.Join(dir, n))
		if i < 3 && !os.IsNotExist(err) {
			t.Errorf("%s should be deleted", n)
		}
		if i >= 3 && err != nil {
			t.Errorf("%s should be kept: %v", n, err)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "notes.txt")); err != nil {
		t.Fatal("unrelated file removed")
	}
	if err := RotateBackups(filepath.Join(dir, "missing"), 5); err != nil {
		t.Fatalf("missing dir: %v", err)
	}
}

func TestApp_LimiterSnapshotRestoreClampsFuture(t *testing.T) {
	ctx := context.Background()
	db := openDB(t)
	now := time.Now()
	ts := []time.Time{now.Add(-2 * time.Hour), now.Add(48 * time.Hour)}
	b, _ := json.Marshal(ts)
	if err := db.SetSetting(ctx, "limiter_day", string(b)); err != nil {
		t.Fatal(err)
	}
	lim := limits.New(limits.Config{AccountPerDay: 2}, nil)
	restoreLimiter(ctx, db, lim, zerolog.Nop())
	snap := lim.Snapshot()
	if len(snap) != 2 {
		t.Fatalf("snapshot %v", snap)
	}
	for _, s := range snap {
		if s.After(time.Now()) {
			t.Fatalf("future timestamp kept: %v", s)
		}
	}
	if err := lim.Allow("a", "c"); err == nil {
		t.Fatal("restored day window not enforced")
	}
	snapshotLimiter(ctx, db, lim, zerolog.Nop())
	v, _, _ := db.GetSetting(ctx, "limiter_day")
	var back []time.Time
	if err := json.Unmarshal([]byte(v), &back); err != nil || len(back) != 2 {
		t.Fatalf("snapshot setting %q %v", v, err)
	}
}

func TestApp_TokenFromEnv(t *testing.T) {
	t.Setenv("PIGEONHOLE_TEST_TOKEN", "short")
	if _, err := TokenFromEnv("PIGEONHOLE_TEST_TOKEN"); err == nil {
		t.Fatal("short token accepted")
	}
	tok := strings.Repeat("a", 32)
	t.Setenv("PIGEONHOLE_TEST_TOKEN", tok)
	got, err := TokenFromEnv("PIGEONHOLE_TEST_TOKEN")
	if err != nil || got != tok {
		t.Fatalf("got %q %v", got, err)
	}
	if _, ok := os.LookupEnv("PIGEONHOLE_TEST_TOKEN"); ok {
		t.Fatal("env not unset")
	}
	if _, err := TokenFromEnv("PIGEONHOLE_TEST_TOKEN"); err == nil {
		t.Fatal("unset env accepted")
	}
}

// Run end to end: ready line, runtime.json 0600 while running, control API reachable,
// runtime.json removed after shutdown.
func TestApp_RuntimeJSON0600(t *testing.T) {
	home := t.TempDir()
	t.Setenv("PIGEONHOLE_HOME", home)
	tok := strings.Repeat("t", 40)
	pr, pw := io.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- Run(ctx, Config{ControlToken: tok, Version: "test", Log: zerolog.Nop(), Ready: pw,
			MCPPort: freePort(t), ControlPort: freePort(t)})
		pw.Close()
	}()
	line, err := bufio.NewReader(pr).ReadString('\n')
	if err != nil {
		cancel()
		t.Fatalf("ready line: %v (run: %v)", err, <-done)
	}
	go io.Copy(io.Discard, pr)
	var ready struct {
		Ready       bool `json:"ready"`
		MCPPort     int  `json:"mcp_port"`
		ControlPort int  `json:"control_port"`
	}
	if err := json.Unmarshal([]byte(line), &ready); err != nil || !ready.Ready || ready.MCPPort == 0 || ready.ControlPort == 0 {
		t.Fatalf("ready line %q: %v", line, err)
	}
	st, err := os.Stat(filepath.Join(home, control.RuntimeFile))
	if err != nil || (runtime.GOOS != "windows" && st.Mode().Perm() != 0o600) {
		t.Fatalf("runtime.json: %v %v", st, err)
	}
	rt, err := control.ReadRuntime(home)
	if err != nil || rt.MCPPort != ready.MCPPort || rt.ControlPort != ready.ControlPort || rt.PID != os.Getpid() || rt.Version != "test" {
		t.Fatalf("runtime %+v %v", rt, err)
	}
	req, _ := http.NewRequest("GET", fmt.Sprintf("http://127.0.0.1:%d/api/status", ready.ControlPort), nil)
	req.Header.Set("X-Control-Token", tok)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || !strings.Contains(string(b), `"state"`) {
		t.Fatalf("status %d %s", resp.StatusCode, b)
	}
	// MCP endpoint answers (401 without a token) and rejects foreign Host headers.
	resp, err = http.Post(fmt.Sprintf("http://127.0.0.1:%d/mcp", ready.MCPPort), "application/json", strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("mcp no token: %d", resp.StatusCode)
	}
	req, _ = http.NewRequest("POST", fmt.Sprintf("http://127.0.0.1:%d/mcp", ready.MCPPort), strings.NewReader("{}"))
	req.Host = "evil.example"
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("mcp foreign host: %d", resp.StatusCode)
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("run: %v", err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("shutdown timed out")
	}
	if _, err := os.Stat(filepath.Join(home, control.RuntimeFile)); !os.IsNotExist(err) {
		t.Fatal("runtime.json not removed on shutdown")
	}
}

func TestApp_SingleInstance(t *testing.T) {
	home := t.TempDir()
	t.Setenv("PIGEONHOLE_HOME", home)
	tok := strings.Repeat("t", 40)
	pr, pw := io.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- Run(ctx, Config{ControlToken: tok, Log: zerolog.Nop(), Ready: pw, MCPPort: freePort(t), ControlPort: freePort(t)})
		pw.Close()
	}()
	if _, err := bufio.NewReader(pr).ReadString('\n'); err != nil {
		cancel()
		t.Fatalf("first instance: %v / %v", err, <-done)
	}
	go io.Copy(io.Discard, pr)
	err := Run(context.Background(), Config{ControlToken: tok, Log: zerolog.Nop(), MCPPort: freePort(t), ControlPort: freePort(t)})
	if !errors.Is(err, ErrAlreadyRunning) {
		t.Fatalf("second instance: %v", err)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	// lock released: a new instance can start
	f, err := lockHome(home)
	if err != nil {
		t.Fatalf("lock not released: %v", err)
	}
	f.Close()
}

func TestApp_KillSwitchFailsClosed(t *testing.T) {
	db := openDB(t)
	lim := limits.New(limits.DefaultConfig(), nil)
	db.Close() // GetSetting now errors
	applyKillSwitch(context.Background(), db, lim, zerolog.Nop())
	if !lim.Killed() {
		t.Fatal("kill switch not on after settings read error")
	}
	if !lim.ReadsBlocked() {
		t.Fatal("reading not blocked after settings read error")
	}
}
