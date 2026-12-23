package control

import (
	"context"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rs/zerolog"

	"github.com/furkanmeclis/pigeonhole/sidecar/internal/gate"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/limits"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/mcpserver"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/monitor"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/store"
)

func TestBridge_RoundTrip(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	db, err := store.Open(ctx, filepath.Join(dir, "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	p, _ := db.CreateProject(ctx, "BridgeProject", "")
	if err := db.AddMember(ctx, p.ID, store.Member{Kind: "contact", JID: "905321111111@s.whatsapp.net", DisplayName: "Ali"}); err != nil {
		t.Fatal(err)
	}
	_, tok, err := db.CreateAgent(ctx, "bridge-agent", false, []string{p.ID})
	if err != nil {
		t.Fatal(err)
	}
	g := gate.New(db.MembershipIndex, gate.StoreResolver(db.PNForLID))
	if err := g.Reload(ctx); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(mcpserver.New(mcpserver.Deps{
		Store: db, Gate: g, Hub: monitor.New(nil), Limiter: limits.New(limits.DefaultConfig(), nil),
		MediaDir: filepath.Join(dir, "media"), OutboxDir: filepath.Join(dir, "outbox"), Log: zerolog.Nop(),
	}))
	t.Cleanup(srv.Close)

	clientSide, bridgeSide := mcp.NewInMemoryTransports()
	done := make(chan error, 1)
	go func() { done <- Bridge(ctx, bridgeSide, srv.URL, tok) }()

	cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "stdio-client", Version: "1"}, nil).Connect(cctx, clientSide, nil)
	if err != nil {
		t.Fatalf("connect through bridge: %v", err)
	}
	call := func(name string, args map[string]any) string {
		t.Helper()
		r, err := cs.CallTool(cctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		var b strings.Builder
		for _, c := range r.Content {
			if tc, ok := c.(*mcp.TextContent); ok {
				b.WriteString(tc.Text)
			}
		}
		if r.IsError {
			t.Fatalf("%s error: %s", name, b.String())
		}
		return b.String()
	}
	call("hello", map[string]any{"client": "bridge-test", "purpose": "round trip"})
	if out := call("list_projects", nil); !strings.Contains(out, "BridgeProject") {
		t.Fatalf("list_projects: %s", out)
	}
	if err := cs.Close(); err != nil {
		t.Logf("client close: %v", err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("bridge returned %v after client close", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("bridge did not exit after client close")
	}
}

func TestBridge_BadTokenFailsInitialize(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	db, err := store.Open(ctx, filepath.Join(dir, "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	g := gate.New(db.MembershipIndex, nil)
	srv := httptest.NewServer(mcpserver.New(mcpserver.Deps{Store: db, Gate: g, Hub: monitor.New(nil),
		Limiter: limits.New(limits.DefaultConfig(), nil), Log: zerolog.Nop()}))
	t.Cleanup(srv.Close)
	clientSide, bridgeSide := mcp.NewInMemoryTransports()
	go func() { _ = Bridge(ctx, bridgeSide, srv.URL, "wag_wrong") }()
	cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if _, err := mcp.NewClient(&mcp.Implementation{Name: "c", Version: "1"}, nil).Connect(cctx, clientSide, nil); err == nil {
		t.Fatal("connect with bad token succeeded")
	}
	if cctx.Err() != nil {
		t.Fatal("client hung instead of getting an error")
	}
}

func TestRuntime_ReadWrite(t *testing.T) {
	home := t.TempDir()
	if _, err := ReadRuntime(home); !errors.Is(err, ErrNotRunning) {
		t.Fatalf("missing runtime.json: %v", err)
	}
	rt := Runtime{MCPPort: 47821, ControlPort: 47822, PID: os.Getpid(), Version: "1.0.0"}
	if err := WriteRuntime(home, rt); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(filepath.Join(home, RuntimeFile))
	if err != nil || (runtime.GOOS != "windows" && st.Mode().Perm() != 0o600) {
		t.Fatalf("perm %v %v", st, err)
	}
	got, err := ReadRuntime(home)
	if err != nil || got != rt {
		t.Fatalf("got %+v err %v", got, err)
	}
	// a stale file from a dead process means "not running"
	rt.PID = 999999
	if err := WriteRuntime(home, rt); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadRuntime(home); !errors.Is(err, ErrNotRunning) {
		t.Fatalf("stale pid: %v", err)
	}
	RemoveRuntime(home)
	if _, err := os.Stat(filepath.Join(home, RuntimeFile)); !os.IsNotExist(err) {
		t.Fatal("not removed")
	}
}

func TestBridge_ExitsWhenServerDies(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	db, err := store.Open(ctx, filepath.Join(dir, "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	p, _ := db.CreateProject(ctx, "P", "")
	_, tok, _ := db.CreateAgent(ctx, "a", false, []string{p.ID})
	g := gate.New(db.MembershipIndex, nil)
	_ = g.Reload(ctx)
	srv := httptest.NewServer(mcpserver.New(mcpserver.Deps{Store: db, Gate: g, Hub: monitor.New(nil),
		Limiter: limits.New(limits.DefaultConfig(), nil), Log: zerolog.Nop()}))
	clientSide, bridgeSide := mcp.NewInMemoryTransports()
	done := make(chan error, 1)
	go func() { done <- Bridge(ctx, bridgeSide, srv.URL, tok) }()
	cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "c", Version: "1"}, nil).Connect(cctx, clientSide, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	srv.CloseClientConnections()
	srv.Close() // sidecar gone
	go func() {
		_, _ = cs.CallTool(cctx, &mcp.CallToolParams{Name: "list_projects", Arguments: map[string]any{}})
	}()
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "Pigeonhole connection lost") {
			t.Fatalf("want connection lost error, got %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("bridge did not exit after the server died")
	}
}
