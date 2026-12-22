package stdioauth

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"github.com/furkanmeclis/pigeonhole/sidecar/internal/keychain"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/oauth"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/store"
)

var ctx = context.Background()

const svc = "app.pigeonhole.test.stdioauth"

type env struct {
	t       *testing.T
	db      *store.DB
	b       *oauth.Broker
	srv     *httptest.Server
	kc      *keychain.Memory
	project string
	mu      sync.Mutex
	out     bytes.Buffer
}

func newEnv(t *testing.T) *env {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "h")
	_ = os.MkdirAll(dir, 0o700)
	db, err := store.Open(ctx, filepath.Join(dir, "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	pr, _ := db.CreateProject(ctx, "P", "")
	b := oauth.New(oauth.Deps{Store: db, Log: zerolog.Nop()})
	mux := http.NewServeMux()
	b.Routes(mux)
	e := &env{t: t, db: db, b: b, srv: httptest.NewServer(mux), kc: &keychain.Memory{}, project: pr.ID}
	t.Cleanup(e.srv.Close)
	return e
}

func (e *env) Write(p []byte) (int, error) { e.mu.Lock(); defer e.mu.Unlock(); return e.out.Write(p) }
func (e *env) said() string                { e.mu.Lock(); defer e.mu.Unlock(); return e.out.String() }

func (e *env) cfg() Config {
	return Config{Base: e.srv.URL, Keychain: e.kc, Service: svc, ClientName: "Claude Desktop", Out: e, Poll: 20 * time.Millisecond}
}

// decide answers the next pending request (approve or deny) once it appears.
func (e *env) decide(approve bool) chan store.Agent {
	ch := make(chan store.Agent, 1)
	go func() {
		for i := 0; i < 500; i++ {
			if v := e.b.Pending(); len(v) > 0 {
				if approve {
					ag, err := e.b.Approve(ctx, v[0].ID, "desktop", false, []string{e.project})
					if err != nil {
						e.t.Error(err)
					}
					ch <- ag
				} else {
					_ = e.b.Deny(v[0].ID)
					ch <- store.Agent{}
				}
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		e.t.Error("no pending request")
	}()
	return ch
}

func TestDeviceFlowThenKeychain(t *testing.T) {
	e := newEnv(t)
	approved := e.decide(true)
	s, err := Start(ctx, e.cfg())
	if err != nil {
		t.Fatal(err)
	}
	ag := <-approved
	tok, err := s.Token(ctx)
	if err != nil || !strings.HasPrefix(tok, "pha_") {
		t.Fatalf("token %q %v", tok, err)
	}
	if got, err := e.db.AgentByToken(ctx, tok); err != nil || got.ID != ag.ID {
		t.Fatalf("token agent %+v %v", got, err)
	}
	// The user saw the matching code, and the refresh token went to the keychain under the
	// agent id.
	if !strings.Contains(e.said(), "Pigeonhole") {
		t.Fatalf("no approval prompt: %q", e.said())
	}
	acc, rt, err := e.kc.Get(svc)
	if err != nil || acc != ag.ID || !strings.HasPrefix(rt, "phr_") {
		t.Fatalf("keychain %q %q %v", acc, rt, err)
	}
	// A second start uses the stored refresh token: no new request, rotated token stored.
	s2, err := Start(ctx, e.cfg())
	if err != nil {
		t.Fatal(err)
	}
	if n := len(e.b.Pending()); n != 0 {
		t.Fatalf("second start opened a request: %d", n)
	}
	tok2, _ := s2.Token(ctx)
	if tok2 == "" || tok2 == tok {
		t.Fatalf("second token %q", tok2)
	}
	if _, rt2, _ := e.kc.Get(svc); rt2 == rt {
		t.Fatal("refresh token not rotated in keychain")
	}
}

func TestTokenRefreshesNearExpiry(t *testing.T) {
	e := newEnv(t)
	e.decide(true)
	now := time.Now()
	c := e.cfg()
	c.Clock = func() time.Time { return now }
	s, err := Start(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	t1, _ := s.Token(ctx)
	now = now.Add(oauth.AccessTTL - 30*time.Second)
	t2, err := s.Token(ctx)
	if err != nil || t2 == t1 {
		t.Fatalf("no refresh near expiry: %v", err)
	}
}

func TestDenied(t *testing.T) {
	e := newEnv(t)
	e.decide(false)
	if _, err := Start(ctx, e.cfg()); !errors.Is(err, ErrDenied) {
		t.Fatalf("want ErrDenied, got %v", err)
	}
	if _, _, err := e.kc.Get(svc); !errors.Is(err, keychain.ErrNotFound) {
		t.Fatal("keychain written on deny")
	}
}

func TestRevokedRefreshFallsBackToDeviceFlow(t *testing.T) {
	e := newEnv(t)
	first := e.decide(true)
	if _, err := Start(ctx, e.cfg()); err != nil {
		t.Fatal(err)
	}
	ag := <-first
	if err := e.db.RevokeAgent(ctx, ag.ID); err != nil {
		t.Fatal(err)
	}
	second := e.decide(true)
	s, err := Start(ctx, e.cfg())
	if err != nil {
		t.Fatal(err)
	}
	ag2 := <-second
	if ag2.ID == ag.ID {
		t.Fatal("same agent")
	}
	if acc, _, _ := e.kc.Get(svc); acc != ag2.ID {
		t.Fatalf("keychain account %q", acc)
	}
	if _, err := s.Token(ctx); err != nil {
		t.Fatal(err)
	}
}
