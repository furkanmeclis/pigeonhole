package stdioauth

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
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
	t         *testing.T
	db        *store.DB
	b         *oauth.Broker
	srv       *httptest.Server
	kc        *keychain.Memory
	project   string
	mu        sync.Mutex
	out       bytes.Buffer
	refreshes atomic.Int32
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
	b := oauth.New(oauth.Deps{Store: db, Log: zerolog.Nop(), DeviceInterval: 10 * time.Millisecond})
	mux := http.NewServeMux()
	b.Routes(mux)
	e := &env{t: t, db: db, b: b, kc: &keychain.Memory{}, project: pr.ID}
	e.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == oauth.PathToken {
			_ = r.ParseForm()
			if r.PostForm.Get("grant_type") == "refresh_token" {
				e.refreshes.Add(1)
			}
		}
		mux.ServeHTTP(w, r)
	}))
	t.Cleanup(e.srv.Close)
	return e
}

func (e *env) Write(p []byte) (int, error) { e.mu.Lock(); defer e.mu.Unlock(); return e.out.Write(p) }
func (e *env) said() string                { e.mu.Lock(); defer e.mu.Unlock(); return e.out.String() }

func (e *env) cfg() Config {
	return Config{Base: e.srv.URL, Keychain: e.kc, Service: svc, ClientName: "Claude Desktop", Out: e, Poll: 20 * time.Millisecond}
}

var acct = keychain.ClientAccount("Claude Desktop")

func (e *env) storedRefresh() string {
	raw, err := e.kc.Get(svc, acct)
	if err != nil {
		return ""
	}
	var st stored
	_ = json.Unmarshal([]byte(raw), &st)
	return st.RefreshToken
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
	raw, err := e.kc.Get(svc, acct)
	var st stored
	_ = json.Unmarshal([]byte(raw), &st)
	rt := st.RefreshToken
	if err != nil || st.AgentID != ag.ID || !strings.HasPrefix(rt, "phr_") {
		t.Fatalf("keychain %+v %v", st, err)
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
	if rt2 := e.storedRefresh(); rt2 == rt {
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
	if _, err := e.kc.Get(svc, acct); !errors.Is(err, keychain.ErrNotFound) {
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
	raw, _ := e.kc.Get(svc, acct)
	var st stored
	_ = json.Unmarshal([]byte(raw), &st)
	if st.AgentID != ag2.ID {
		t.Fatalf("keychain agent %q", st.AgentID)
	}
	if _, err := s.Token(ctx); err != nil {
		t.Fatal(err)
	}
}

// Concurrent requests near expiry share one refresh, and the Keychain keeps the new token.
func TestConcurrentRefreshIsSingleFlight(t *testing.T) {
	e := newEnv(t)
	e.decide(true)
	var mu sync.Mutex
	now := time.Now()
	c := e.cfg()
	c.Clock = func() time.Time { mu.Lock(); defer mu.Unlock(); return now }
	s, err := Start(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	now = now.Add(oauth.AccessTTL)
	mu.Unlock()
	before := e.refreshes.Load()
	var wg sync.WaitGroup
	toks := make([]string, 16)
	errs := make([]error, 16)
	for i := range toks {
		wg.Add(1)
		go func(i int) { defer wg.Done(); toks[i], errs[i] = s.Token(ctx) }(i)
	}
	wg.Wait()
	for i := range toks {
		if errs[i] != nil || toks[i] != toks[0] {
			t.Fatalf("caller %d: %q %v", i, toks[i], errs[i])
		}
	}
	if n := e.refreshes.Load() - before; n != 1 {
		t.Fatalf("refresh calls: %d", n)
	}
	s.mu.Lock()
	cur := s.refresh
	s.mu.Unlock()
	if got := e.storedRefresh(); got == "" || got != cur {
		t.Fatalf("keychain lost the new token: %q vs %q", got, cur)
	}
}

// A failed refresh deletes the Keychain item only if it still holds the failed token.
func TestFailedRefreshKeepsNewerStoredToken(t *testing.T) {
	e := newEnv(t)
	e.decide(true)
	s, err := Start(ctx, e.cfg())
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(stored{AgentID: "x", RefreshToken: "phr_newer"})
	_ = e.kc.Set(svc, acct, string(b))
	s.dropIfStored("phr_older")
	if e.storedRefresh() != "phr_newer" {
		t.Fatal("newer token deleted")
	}
	s.dropIfStored("phr_newer")
	if e.storedRefresh() != "" {
		t.Fatal("failed token kept")
	}
}

// Two stdio clients keep separate connections.
func TestTwoClientsSeparateTokens(t *testing.T) {
	e := newEnv(t)
	e.decide(true)
	a, err := Start(ctx, e.cfg())
	if err != nil {
		t.Fatal(err)
	}
	e.decide(true)
	c2 := e.cfg()
	c2.ClientName = "Other App"
	b, err := Start(ctx, c2)
	if err != nil {
		t.Fatal(err)
	}
	if a.agentID == b.agentID {
		t.Fatal("clients share an agent")
	}
	ra, _ := e.kc.Get(svc, acct)
	rb, _ := e.kc.Get(svc, keychain.ClientAccount("Other App"))
	if ra == "" || rb == "" || ra == rb {
		t.Fatalf("items %q %q", ra, rb)
	}
	// Restarting the first client reuses its own connection.
	a2, err := Start(ctx, e.cfg())
	if err != nil || a2.agentID != a.agentID {
		t.Fatalf("restart: %v %q vs %q", err, a2.agentID, a.agentID)
	}
}

// A restart while the owner has not answered resumes the same request.
func TestPendingDeviceRequestResumes(t *testing.T) {
	e := newEnv(t)
	dir := t.TempDir()
	c := e.cfg()
	c.PendingDir = dir
	cctx, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { _, err := Start(cctx, c); done <- err }()
	// Wait until the bridge has saved the request, not just until the server has it: the
	// file is written after the response arrives.
	saved := func() bool {
		files, _ := filepath.Glob(filepath.Join(dir, "device-*.json"))
		return len(files) == 1
	}
	for i := 0; i < 500 && !saved(); i++ {
		time.Sleep(10 * time.Millisecond)
	}
	first := e.b.Pending()
	cancel() // the client gives up (e.g. initialize timeout) before approval
	<-done
	files, _ := filepath.Glob(filepath.Join(dir, "device-*.json"))
	if len(files) != 1 {
		t.Fatalf("pending files %v", files)
	}
	if fi, _ := os.Stat(files[0]); runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", fi.Mode())
	}
	e.decide(true)
	s, err := Start(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	if len(first) != 1 || len(e.b.Pending()) != 0 {
		t.Fatalf("pending before %d after %d", len(first), len(e.b.Pending()))
	}
	if !strings.Contains(e.said(), "Still waiting") {
		t.Fatalf("no resume: %q", e.said())
	}
	if _, err := s.Token(ctx); err != nil {
		t.Fatal(err)
	}
	if files, _ := filepath.Glob(filepath.Join(dir, "device-*.json")); len(files) != 0 {
		t.Fatalf("pending file left: %v", files)
	}
}

// A leftover item from before per-client accounts (account = agent id, bare refresh token)
// is removed on start; it is never used.
func TestStartDropsLegacyKeychainItem(t *testing.T) {
	e := newEnv(t)
	_ = e.kc.Set(svc, "agt_old", "phr_old")
	approved := e.decide(true)
	if _, err := Start(ctx, e.cfg()); err != nil {
		t.Fatal(err)
	}
	<-approved
	if _, err := e.kc.Get(svc, "agt_old"); !errors.Is(err, keychain.ErrNotFound) {
		t.Fatalf("legacy item kept: %v", err)
	}
	if e.storedRefresh() == "" {
		t.Fatal("client item missing")
	}
}

// Two bridges with the same client name share one Keychain item. A bridge whose in-memory
// refresh token was rotated by the other one adopts the stored token instead of presenting
// the stale one (which reuse detection would answer by revoking the connection).
func TestSameClientTwoBridgesShareRotation(t *testing.T) {
	e := newEnv(t)
	approved := e.decide(true)
	var mu sync.Mutex
	now := time.Now()
	c := e.cfg()
	c.PendingDir = t.TempDir()
	c.Clock = func() time.Time { mu.Lock(); defer mu.Unlock(); return now }
	a, err := Start(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	ag := <-approved
	b, err := Start(ctx, c) // refreshes with the stored token: a's token is now stale
	if err != nil {
		t.Fatal(err)
	}
	for round := 0; round < 3; round++ {
		mu.Lock()
		now = now.Add(oauth.AccessTTL)
		mu.Unlock()
		var wg sync.WaitGroup
		errs := make([]error, 8)
		for i := range errs {
			src := a
			if i%2 == 1 {
				src = b
			}
			wg.Add(1)
			go func(i int, src *Source) { defer wg.Done(); _, errs[i] = src.Token(ctx) }(i, src)
		}
		wg.Wait()
		for i, err := range errs {
			if err != nil {
				t.Fatalf("round %d caller %d: %v", round, i, err)
			}
		}
	}
	if _, err := e.db.AgentByID(ctx, ag.ID); err != nil {
		t.Fatalf("connection revoked: %v", err)
	}
	if a.agentID != ag.ID || b.agentID != ag.ID {
		t.Fatalf("agents %q %q want %q", a.agentID, b.agentID, ag.ID)
	}
	a.mu.Lock()
	ra := a.refresh
	a.mu.Unlock()
	b.mu.Lock()
	rb := b.refresh
	b.mu.Unlock()
	if s := e.storedRefresh(); s != ra && s != rb {
		t.Fatalf("keychain holds neither bridge's token")
	}
}

// failingDelete is a keychain whose deletes fail; it counts Accounts calls.
type failingDelete struct {
	*keychain.Memory
	lists atomic.Int32
}

func (f *failingDelete) Accounts(service string) ([]string, error) {
	f.lists.Add(1)
	return f.Memory.Accounts(service)
}

func (f *failingDelete) Delete(service, account string) error {
	if account == "agt_old" {
		return errors.New("not allowed")
	}
	return f.Memory.Delete(service, account)
}

// A legacy item that cannot be deleted does not fail Start, and is not retried later.
func TestLegacyDropFailureNotRetried(t *testing.T) {
	e := newEnv(t)
	kc := &failingDelete{Memory: e.kc}
	_ = kc.Set(svc, "agt_old", "phr_old")
	c := e.cfg()
	c.Keychain = kc
	c.PendingDir = t.TempDir()
	e.decide(true)
	if _, err := Start(ctx, c); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(e.said(), "could not remove an old Keychain item") {
		t.Fatalf("no message: %q", e.said())
	}
	if _, err := Start(ctx, c); err != nil { // reuses the stored connection
		t.Fatal(err)
	}
	if n := kc.lists.Load(); n != 1 {
		t.Fatalf("legacy cleanup attempted %d times", n)
	}
}

// A busy or failing server (429, 5xx) does not cost the stored connection.
func TestTransientRefreshErrorKeepsToken(t *testing.T) {
	e := newEnv(t)
	approved := e.decide(true)
	if _, err := Start(ctx, e.cfg()); err != nil {
		t.Fatal(err)
	}
	<-approved
	rt := e.storedRefresh()
	for _, code := range []int{http.StatusTooManyRequests, http.StatusServiceUnavailable} {
		down := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(code)
			_, _ = w.Write([]byte(`{"error":"temporarily_unavailable"}`))
		}))
		c := e.cfg()
		c.Base = down.URL
		_, err := Start(ctx, c)
		down.Close()
		if err == nil {
			t.Fatalf("%d: start succeeded against a failing server", code)
		}
		if got := e.storedRefresh(); got != rt {
			t.Fatalf("%d: stored token dropped or changed", code)
		}
	}
}

// Without prompting, a missing or revoked connection is an error and the owner is not asked.
func TestNoPrompt(t *testing.T) {
	e := newEnv(t)
	c := e.cfg()
	c.NoPrompt = true
	if _, err := Start(ctx, c); !errors.Is(err, ErrRefused) {
		t.Fatalf("nothing stored: %v", err)
	}
	ag := e.decide(true)
	if _, err := Start(ctx, e.cfg()); err != nil {
		t.Fatal(err)
	}
	if _, err := Start(ctx, c); err != nil {
		t.Fatalf("stored connection: %v", err)
	}
	said := e.said()
	if err := e.db.RevokeAgent(ctx, (<-ag).ID); err != nil {
		t.Fatal(err)
	}
	if _, err := Start(ctx, c); !errors.Is(err, ErrRefused) {
		t.Fatalf("revoked: %v", err)
	}
	if e.said() != said {
		t.Fatalf("asked the owner: %s", e.said())
	}
}

// The bridge learns the code that the app shows, and only when the owner is asked.
func TestOnPending(t *testing.T) {
	e := newEnv(t)
	c := e.cfg()
	var codes []string
	c.OnPending = func(code string) {
		if v := e.b.Pending(); len(v) != 1 || v[0].Code != code {
			t.Errorf("code %q, pending %+v", code, v)
		}
		codes = append(codes, code)
		e.decide(true)
	}
	for range 2 { // the second start uses the stored connection
		if _, err := Start(ctx, c); err != nil {
			t.Fatal(err)
		}
	}
	if len(codes) != 1 {
		t.Fatalf("asked %d times, want once", len(codes))
	}
}
