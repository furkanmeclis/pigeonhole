package control

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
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

// restartable is a Pigeonhole whose MCP listener can go away and come back with new, empty
// sessions, on another port.
type restartable struct {
	t     *testing.T
	h     func() http.Handler
	srv   *httptest.Server
	url   atomic.Value // string; "" = not running
	dials atomic.Int32 // Dial calls with again=true
	deny  atomic.Bool  // Dial refuses
}

func (r *restartable) up() {
	r.srv = httptest.NewServer(r.h())
	r.url.Store(r.srv.URL)
}

func (r *restartable) down() {
	r.url.Store("")
	r.srv.CloseClientConnections()
	r.srv.Close()
}

func (r *restartable) dial(tok string) func(context.Context, bool) (Target, error) {
	return func(_ context.Context, again bool) (Target, error) {
		if again {
			r.dials.Add(1)
		}
		if r.deny.Load() {
			return Target{}, ErrAccess
		}
		u := r.url.Load().(string)
		if u == "" {
			return Target{}, ErrNotRunning
		}
		return Target{Endpoint: u, Token: func(context.Context) (string, error) { return tok, nil }}, nil
	}
}

func newRestartable(t *testing.T, h func() http.Handler) *restartable {
	r := &restartable{t: t, h: h}
	r.up()
	t.Cleanup(func() { r.srv.CloseClientConnections(); r.srv.Close() })
	return r
}

// realServer is the actual MCP server on a store that outlives restarts.
func realServer(t *testing.T) (r *restartable, db *store.DB, agentID, tok string) {
	t.Helper()
	ctx := context.Background()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	p, err := db.CreateProject(ctx, "BridgeProject", "")
	if err != nil {
		t.Fatal(err)
	}
	ag, tok, err := db.CreateAgent(ctx, "a", false, []string{p.ID})
	if err != nil {
		t.Fatal(err)
	}
	r = newRestartable(t, func() http.Handler {
		return mcpserver.New(mcpserver.Deps{Store: db, Gate: gate.New(db.MembershipIndex, nil), Hub: monitor.New(nil),
			Limiter: limits.New(limits.DefaultConfig(), nil), Log: zerolog.Nop()})
	})
	return r, db, ag.ID, tok
}

// fakeServer has one tool, "work", that counts its calls and blocks while block is set.
func fakeServer(t *testing.T) (r *restartable, calls *atomic.Int32, block *atomic.Bool) {
	calls, block = &atomic.Int32{}, &atomic.Bool{}
	r = newRestartable(t, func() http.Handler {
		ms := mcp.NewServer(&mcp.Implementation{Name: "fake", Version: "1"}, nil)
		mcp.AddTool(ms, &mcp.Tool{Name: "work"}, func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, any, error) {
			calls.Add(1)
			if block.Load() {
				<-ctx.Done()
			}
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "worked"}}}, nil, nil
		})
		return mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return ms }, nil)
	})
	return r, calls, block
}

func startBridge(t *testing.T, c BridgeConfig, o *mcp.ClientOptions) (*mcp.ClientSession, chan error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	t.Cleanup(cancel)
	client, local := mcp.NewInMemoryTransports()
	c.Local = local
	done := make(chan error, 1)
	go func() { done <- RunBridge(ctx, c) }()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "c", Version: "1"}, o).Connect(ctx, client, nil)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() { cs.Close() })
	return cs, done
}

func callTool(t *testing.T, cs *mcp.ClientSession, name string, args map[string]any) (string, bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	r, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	var b strings.Builder
	for _, c := range r.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			b.WriteString(tc.Text)
		}
	}
	return b.String(), r.IsError
}

func waitUntil(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("timed out: " + what)
		}
	}
}

var helloArgs = map[string]any{"client": "test", "purpose": "restart"}

// After a restart the next call works at once, on another port too and without a new hello.
func TestBridge_ResumesAfterRestart(t *testing.T) {
	r, _, _, tok := realServer(t)
	cs, _ := startBridge(t, BridgeConfig{Dial: r.dial(tok)}, nil)
	if out, bad := callTool(t, cs, "hello", helloArgs); bad {
		t.Fatal(out)
	}
	for range 3 {
		r.down()
		r.up()
		if out, bad := callTool(t, cs, "list_projects", nil); bad || !strings.Contains(out, "BridgeProject") {
			t.Fatalf("after restart: %q", out)
		}
	}
	if n := r.dials.Load(); n != 3 {
		t.Fatalf("%d reconnects, want 3", n)
	}
}

// hello is only repeated for a client that called it.
func TestBridge_DoesNotInventHello(t *testing.T) {
	r, _, _, tok := realServer(t)
	cs, _ := startBridge(t, BridgeConfig{Dial: r.dial(tok)}, nil)
	r.down()
	r.up()
	if out, bad := callTool(t, cs, "list_projects", nil); !bad || out != "call hello first" {
		t.Fatalf("got %q", out)
	}
}

// Many calls at once share one new session, and each runs once.
func TestBridge_ConcurrentCallsShareReconnect(t *testing.T) {
	r, calls, _ := fakeServer(t)
	cs, _ := startBridge(t, BridgeConfig{Dial: r.dial("x")}, nil)
	r.down()
	r.up()
	errs := make(chan error, 8)
	for range cap(errs) {
		go func() {
			res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "work"})
			if err == nil && res.IsError {
				err = errors.New("tool error")
			}
			errs <- err
		}()
	}
	for range cap(errs) {
		if err := <-errs; err != nil {
			t.Error(err)
		}
	}
	if d, n := r.dials.Load(), calls.Load(); d != 1 || n != 8 {
		t.Fatalf("%d reconnects, %d calls; want 1 and 8", d, n)
	}
}

func TestBridge_WaitsForAStoppedServer(t *testing.T) {
	r, _, _ := fakeServer(t)
	cs, done := startBridge(t, BridgeConfig{Dial: r.dial("x"), ReconnectWait: 300 * time.Millisecond}, nil)
	r.down()
	if out, bad := callTool(t, cs, "work", nil); !bad || !strings.Contains(out, "not reachable") {
		t.Fatalf("got %q", out)
	}
	select {
	case err := <-done:
		t.Fatalf("bridge ended: %v", err)
	default:
	}
	r.up()
	if out, bad := callTool(t, cs, "work", nil); bad {
		t.Fatalf("got %q", out)
	}
}

// A call that was running when Pigeonhole went away may have sent a message: it is answered
// with an error and never repeated.
func TestBridge_InterruptedCallIsNotRepeated(t *testing.T) {
	r, calls, block := fakeServer(t)
	cs, _ := startBridge(t, BridgeConfig{Dial: r.dial("x")}, nil)
	block.Store(true)
	type result struct {
		out string
		bad bool
	}
	got := make(chan result, 1)
	go func() {
		out, bad := callTool(t, cs, "work", nil)
		got <- result{out, bad}
	}()
	waitUntil(t, "call running", func() bool { return calls.Load() == 1 })
	block.Store(false)
	r.down()
	r.up()
	if g := <-got; !g.bad || !strings.Contains(g.out, "interrupted") {
		t.Fatalf("got %+v", g)
	}
	if n := calls.Load(); n != 1 {
		t.Fatalf("ran %d times", n)
	}
	if out, bad := callTool(t, cs, "work", nil); bad {
		t.Fatalf("next call: %q", out)
	}
}

// A call that the client cancelled while Pigeonhole was away must not run later.
func TestBridge_CancelledCallIsNotSentLater(t *testing.T) {
	r, calls, _ := fakeServer(t)
	cs, _ := startBridge(t, BridgeConfig{Dial: r.dial("x")}, nil)
	r.down()
	ctx, cancel := context.WithCancel(context.Background())
	gone := make(chan struct{})
	go func() {
		defer close(gone)
		_, _ = cs.CallTool(ctx, &mcp.CallToolParams{Name: "work"})
	}()
	waitUntil(t, "reconnecting", func() bool { return r.dials.Load() > 0 })
	cancel()
	<-gone
	time.Sleep(50 * time.Millisecond) // the cancellation passes the bridge
	r.up()
	if out, bad := callTool(t, cs, "work", nil); bad {
		t.Fatal(out)
	}
	time.Sleep(100 * time.Millisecond)
	if n := calls.Load(); n != 1 {
		t.Fatalf("%d calls ran, want only the second", n)
	}
}

// Denied path: a revoked agent gets no new session and the bridge ends.
func TestBridge_RevokedAgentEnds(t *testing.T) {
	r, db, agentID, tok := realServer(t)
	cs, done := startBridge(t, BridgeConfig{Dial: r.dial(tok)}, nil)
	callTool(t, cs, "hello", helloArgs)
	if err := db.RevokeAgent(context.Background(), agentID); err != nil {
		t.Fatal(err)
	}
	r.deny.Store(true)
	if out, bad := callTool(t, cs, "list_projects", nil); !bad || !strings.Contains(out, "no longer accepts") {
		t.Fatalf("got %q", out)
	}
	select {
	case err := <-done:
		if !errors.Is(err, ErrAccess) {
			t.Fatalf("got %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("bridge did not end")
	}
}

// While the owner has not answered, the client gets the handshake, the tools and a reason;
// after the approval the same client works on.
func TestBridge_AnswersWhileApprovalIsPending(t *testing.T) {
	r, _, _, tok := realServer(t)
	a := &Approval{}
	a.Server = mcpserver.Stub(a.Message)
	answers := make(chan error)
	var asked atomic.Int32
	changed := make(chan struct{}, 4)
	cs, _ := startBridge(t, BridgeConfig{Approval: a, Dial: func(ctx context.Context, again bool) (Target, error) {
		if !again {
			a.Pending([]string{"AAA-111", "BBB-222"}[asked.Add(1)-1])
			if err := <-answers; err != nil {
				return Target{}, err
			}
		}
		return r.dial(tok)(ctx, again)
	}}, &mcp.ClientOptions{ToolListChangedHandler: func(context.Context, *mcp.ToolListChangedRequest) { changed <- struct{}{} }})

	tools, err := cs.ListTools(context.Background(), nil)
	if err != nil || len(tools.Tools) < 10 {
		t.Fatalf("tools while pending: %v %v", tools, err)
	}
	if out, bad := callTool(t, cs, "hello", helloArgs); !bad || !strings.Contains(out, "AAA-111") {
		t.Fatalf("got %q", out)
	}
	// Nobody answered: only the next call asks again.
	answers <- ErrApprovalExpired
	time.Sleep(50 * time.Millisecond)
	if n := asked.Load(); n != 1 {
		t.Fatalf("asked %d times without a call", n)
	}
	if out, bad := callTool(t, cs, "hello", helloArgs); !bad || !strings.Contains(out, "expired") {
		t.Fatalf("got %q", out)
	}
	waitUntil(t, "second request", func() bool { return asked.Load() == 2 })
	if out, _ := callTool(t, cs, "hello", helloArgs); !strings.Contains(out, "BBB-222") {
		t.Fatalf("got %q", out)
	}
	answers <- nil
	select {
	case <-changed:
	case <-time.After(5 * time.Second):
		t.Fatal("client was not told about the change")
	}
	waitUntil(t, "approved", func() bool { _, bad := callTool(t, cs, "hello", helloArgs); return !bad })
	if out, bad := callTool(t, cs, "list_projects", nil); bad || !strings.Contains(out, "BridgeProject") {
		t.Fatalf("got %q", out)
	}
}

// Denied path: the bridge ends when the owner says no.
func TestBridge_DeniedApprovalEnds(t *testing.T) {
	a := &Approval{}
	a.Server = mcpserver.Stub(a.Message)
	deny := make(chan struct{})
	_, done := startBridge(t, BridgeConfig{Approval: a, Dial: func(context.Context, bool) (Target, error) {
		a.Pending("AAA-111")
		<-deny
		return Target{}, ErrAccess
	}}, nil)
	close(deny)
	select {
	case err := <-done:
		if !errors.Is(err, ErrAccess) {
			t.Fatalf("got %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("bridge did not end")
	}
}
