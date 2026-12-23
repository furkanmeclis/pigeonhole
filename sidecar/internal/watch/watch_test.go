package watch

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"github.com/furkanmeclis/pigeonhole/sidecar/internal/gate"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/limits"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/mcpserver"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/model"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/monitor"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/store"
)

const chat = "905321111111@s.whatsapp.net"

// lines collects output lines.
type lines struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *lines) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func (l *lines) all(t *testing.T) (out []map[string]any) {
	t.Helper()
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, s := range strings.Split(strings.TrimSpace(l.buf.String()), "\n") {
		if s == "" {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(s), &m); err != nil {
			t.Fatalf("not a JSON line: %q", s)
		}
		out = append(out, m)
	}
	return out
}

// env is a real MCP server over a real store; start replaces it like a restart of Pigeonhole.
type env struct {
	t       *testing.T
	db      *store.DB
	g       *gate.Gate
	lim     *limits.Limiter
	project string
	agent   store.Agent
	token   string
	out     lines
	log     lines

	mu  sync.Mutex
	hub *monitor.Hub
	srv *httptest.Server
}

func newEnv(t *testing.T) *env {
	t.Helper()
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "h")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(ctx, filepath.Join(dir, "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	p, err := db.CreateProject(ctx, "P", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AddMember(ctx, p.ID, store.Member{Kind: "contact", JID: chat, DisplayName: "A"}); err != nil {
		t.Fatal(err)
	}
	e := &env{t: t, db: db, project: p.ID, lim: limits.New(limits.DefaultConfig(), nil)}
	if e.agent, e.token, err = db.CreateAgent(ctx, "watcher", false, []string{p.ID}); err != nil {
		t.Fatal(err)
	}
	e.g = gate.New(db.MembershipIndex, gate.StoreResolver(db.PNForLID))
	if err := e.g.Reload(ctx); err != nil {
		t.Fatal(err)
	}
	e.start()
	t.Cleanup(func() { e.stop() })
	return e
}

func (e *env) start() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.hub = monitor.New(nil)
	e.srv = httptest.NewServer(mcpserver.New(mcpserver.Deps{Store: e.db, Gate: e.g, Hub: e.hub, Limiter: e.lim, Log: zerolog.Nop(), RevokePoll: 20 * time.Millisecond}))
}

func (e *env) stop() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.srv != nil {
		e.srv.CloseClientConnections()
		e.srv.Close()
		e.srv = nil
	}
}

func (e *env) dial(context.Context, bool) (Target, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.srv == nil {
		return Target{}, errors.New("not running")
	}
	return Target{Endpoint: e.srv.URL, Token: func(context.Context) (string, error) { return e.token, nil }}, nil
}

func (e *env) arrive(id string) {
	e.t.Helper()
	ev := model.Event{ID: id, Chat: chat, Sender: chat, TS: time.Now(), Type: "text", Text: "hi " + id}
	if err := e.db.SaveMessage(context.Background(), ev); err != nil {
		e.t.Fatal(err)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.hub.Publish(ev, []string{e.project})
}

func (e *env) run(since string) (stop func(), done chan error) {
	ctx, cancel := context.WithCancel(context.Background())
	done = make(chan error, 1)
	go func() {
		done <- Run(ctx, Config{Dial: e.dial, Project: e.project, Since: since, Out: &e.out, Log: &e.log, wait: 1, backoff: 10 * time.Millisecond})
	}()
	e.t.Cleanup(cancel)
	return cancel, done
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("timed out: %s", what)
}

func (e *env) monitors() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return len(e.hub.Active())
}

func (e *env) wantIDs(want string) {
	e.t.Helper()
	got := ""
	eventually(e.t, "lines "+want, func() bool {
		got = ""
		for _, l := range e.out.all(e.t) {
			got += fmt.Sprint(l["id"], " ")
		}
		return len(got) >= len(want)
	})
	if got != want {
		e.t.Fatalf("ids %q, want %q", got, want)
	}
}

func ended(t *testing.T, done chan error) error {
	t.Helper()
	select {
	case err := <-done:
		return err
	case <-time.After(10 * time.Second):
		t.Fatal("still running")
		return nil
	}
}

func TestWatch_PrintsEventsWithASafeCursor(t *testing.T) {
	e := newEnv(t)
	for _, id := range []string{"M0", "M1", "M2"} {
		e.arrive(id)
	}
	stop, done := e.run("M0")
	e.wantIDs("M1 M2 ")
	ls := e.out.all(t)
	// M1 and M2 came in one batch: a reader that stops after M1 must get M2 again.
	if ls[0]["cursor"] != "M0" || ls[1]["cursor"] != "M2" || ls[1]["text"] != "hi M2" || ls[1]["type"] != "text" {
		t.Fatalf("%v", ls)
	}
	time.Sleep(1200 * time.Millisecond) // an empty wait prints nothing
	e.arrive("M3")
	e.wantIDs("M1 M2 M3 ")
	stop()
	if err := ended(t, done); err != nil {
		t.Fatal(err)
	}
	if n := e.monitors(); n != 0 {
		t.Fatalf("%d monitors left open", n)
	}
}

func TestWatch_ResumesClosedMonitorAndRestart(t *testing.T) {
	e := newEnv(t)
	e.arrive("M0")
	_, _ = e.run("")
	eventually(t, "monitor", func() bool { return e.monitors() == 1 })
	e.arrive("M1")
	e.wantIDs("M1 ")

	e.hub.CloseProject(e.project) // as when the owner edits the project's chats
	e.arrive("M2")
	e.wantIDs("M1 M2 ")

	e.stop()
	ev := model.Event{ID: "M3", Chat: chat, Sender: chat, TS: time.Now(), Type: "text", Text: "x"}
	if err := e.db.SaveMessage(context.Background(), ev); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	e.start()
	e.wantIDs("M1 M2 M3 ")
}

func TestWatch_StopsWhenRefused(t *testing.T) {
	ctx := context.Background()
	for name, tc := range map[string]struct {
		do   func(e *env) error
		want string
	}{
		"project taken away": {func(e *env) error {
			_, err := e.db.SetAgentProjects(ctx, e.agent.ID, nil)
			e.hub.CloseAgentExcept(e.agent.ID, nil)
			return err
		}, "removed this agent's access"},
		"agent revoked": {func(e *env) error { return e.db.RevokeAgent(ctx, e.agent.ID) }, ""},
		"access paused": {func(e *env) error { e.lim.SetBlockReads(true); e.lim.SetKill(true); return nil }, "paused by the owner"},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			_, done := e.run("")
			eventually(t, "monitor", func() bool { return e.monitors() == 1 })
			if err := tc.do(e); err != nil {
				t.Fatal(err)
			}
			err := ended(t, done)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err %v", err)
			}
			if len(e.out.all(t)) != 0 {
				t.Fatalf("printed %v", e.out.all(t))
			}
		})
	}
	t.Run("project never granted", func(t *testing.T) {
		e := newEnv(t)
		e.project = "prj_other"
		_, done := e.run("")
		if err := ended(t, done); err == nil || !strings.Contains(err.Error(), "not permitted") {
			t.Fatalf("err %v", err)
		}
	})
	t.Run("token refused", func(t *testing.T) {
		e := newEnv(t)
		e.token = "wag_wrong"
		_, done := e.run("")
		if err := ended(t, done); !errors.Is(err, ErrAccess) {
			t.Fatalf("err %v", err)
		}
	})
	t.Run("not running at start", func(t *testing.T) {
		e := newEnv(t)
		e.stop()
		_, done := e.run("")
		if err := ended(t, done); err == nil {
			t.Fatal("no error")
		}
	})
}

var _ http.RoundTripper = (*bearer)(nil)
