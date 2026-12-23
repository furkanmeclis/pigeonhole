package oauth

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"github.com/furkanmeclis/pigeonhole/sidecar/internal/peerproc"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/store"
)

var ctx = context.Background()

type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *fakeClock) Add(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

type env struct {
	t       *testing.T
	db      *store.DB
	b       *Broker
	srv     *httptest.Server
	clock   *fakeClock
	project string
	cli     *http.Client
	changes chan []View
}

func newEnv(t *testing.T) *env {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "home")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(ctx, filepath.Join(dir, "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	pr, err := db.CreateProject(ctx, "P", "")
	if err != nil {
		t.Fatal(err)
	}
	clock := &fakeClock{t: time.Now()}
	b := New(Deps{Store: db, Log: zerolog.Nop(), Clock: clock.Now})
	e := &env{t: t, db: db, b: b, clock: clock, project: pr.ID, changes: make(chan []View, 64)}
	b.OnChange(func(v []View) { e.changes <- v })
	mux := http.NewServeMux()
	b.Routes(mux)
	e.srv = httptest.NewServer(mux)
	t.Cleanup(e.srv.Close)
	jar, _ := cookiejar.New(nil)
	e.cli = &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return e
}

func (e *env) url(p string) string { return e.srv.URL + p }

func (e *env) getJSON(p string, out any) int {
	e.t.Helper()
	resp, err := e.cli.Get(e.url(p))
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	if out != nil {
		_ = json.NewDecoder(resp.Body).Decode(out)
	}
	return resp.StatusCode
}

func (e *env) postForm(p string, v url.Values) (int, map[string]any) {
	e.t.Helper()
	resp, err := e.cli.PostForm(e.url(p), v)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	var m map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&m)
	return resp.StatusCode, m
}

func (e *env) register(name string, uris ...string) (int, map[string]any) {
	e.t.Helper()
	b, _ := json.Marshal(map[string]any{"client_name": name, "redirect_uris": uris})
	resp, err := e.cli.Post(e.url(PathRegister), "application/json", strings.NewReader(string(b)))
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	var m map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&m)
	return resp.StatusCode, m
}

func verifier() (string, string) {
	var b [32]byte
	_, _ = rand.Read(b[:])
	v := base64.RawURLEncoding.EncodeToString(b[:])
	return v, pkceS256(v)
}

const redirect = "http://127.0.0.1:5555/callback"

type flow struct {
	clientID, verifier, challenge, state string
	requestID, match                     string
}

var reqIDRe = regexp.MustCompile(`var id = "([0-9a-f]+)"`)
var codeRe = regexp.MustCompile(`<div class="code">([A-Z0-9-]+)</div>`)

// startAuthorize registers a client and opens the authorize page.
func (e *env) startAuthorize(name string) flow {
	e.t.Helper()
	code, reg := e.register(name, redirect)
	if code != http.StatusCreated {
		e.t.Fatalf("register: %d %v", code, reg)
	}
	f := flow{clientID: reg["client_id"].(string), state: "st-1"}
	f.verifier, f.challenge = verifier()
	page := e.authorizePage(f, nil)
	m := reqIDRe.FindStringSubmatch(page)
	c := codeRe.FindStringSubmatch(page)
	if m == nil || c == nil {
		e.t.Fatalf("page lacks request id or code:\n%s", page)
	}
	f.requestID, f.match = m[1], c[1]
	return f
}

func (e *env) authorizeURL(f flow, mod func(url.Values)) string {
	q := url.Values{
		"response_type":         {"code"},
		"client_id":             {f.clientID},
		"redirect_uri":          {redirect},
		"code_challenge":        {f.challenge},
		"code_challenge_method": {"S256"},
		"state":                 {f.state},
		"resource":              {e.srv.URL + "/mcp"},
	}
	if mod != nil {
		mod(q)
	}
	return e.url(PathAuthorize + "?" + q.Encode())
}

func (e *env) authorizePage(f flow, mod func(url.Values)) string {
	e.t.Helper()
	resp, err := e.cli.Get(e.authorizeURL(f, mod))
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		e.t.Fatalf("authorize: %d %s", resp.StatusCode, b)
	}
	csp := resp.Header.Get("Content-Security-Policy")
	if !strings.Contains(csp, "default-src 'none'") || strings.Contains(csp, "unsafe-inline") {
		e.t.Fatalf("CSP: %q", csp)
	}
	return string(b)
}

func (e *env) status(f flow) map[string]string {
	e.t.Helper()
	var m map[string]string
	e.getJSON(PathAuthorizeStatus+"?request="+f.requestID, &m)
	return m
}

func (e *env) approve(id string) store.Agent {
	e.t.Helper()
	ag, err := e.b.Approve(ctx, id, "claude-code", true, []string{e.project})
	if err != nil {
		e.t.Fatal(err)
	}
	return ag
}

func codeFrom(t *testing.T, redirectURL string) url.Values {
	t.Helper()
	u, err := url.Parse(redirectURL)
	if err != nil || !strings.HasPrefix(redirectURL, redirect+"?") {
		t.Fatalf("redirect %q", redirectURL)
	}
	return u.Query()
}

func (e *env) exchange(f flow, code string, mod func(url.Values)) (int, map[string]any) {
	v := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {redirect},
		"client_id":     {f.clientID},
		"code_verifier": {f.verifier},
	}
	if mod != nil {
		mod(v)
	}
	return e.postForm(PathToken, v)
}

func TestMetadata(t *testing.T) {
	e := newEnv(t)
	var prm, asm map[string]any
	if c := e.getJSON(PathResourceMetaMCP, &prm); c != 200 {
		t.Fatalf("prm %d", c)
	}
	if prm["resource"] != e.srv.URL+"/mcp" || prm["authorization_servers"].([]any)[0] != e.srv.URL {
		t.Fatalf("prm=%v", prm)
	}
	if c := e.getJSON(PathServerMeta, &asm); c != 200 {
		t.Fatalf("asm %d", c)
	}
	if asm["issuer"] != e.srv.URL || asm["token_endpoint"] != e.srv.URL+PathToken ||
		asm["code_challenge_methods_supported"].([]any)[0] != "S256" {
		t.Fatalf("asm=%v", asm)
	}
}

func TestAuthorizationCode_RoundTrip(t *testing.T) {
	e := newEnv(t)
	f := e.startAuthorize("Claude Code")
	if v := <-e.changes; len(v) != 1 || v[0].ClientName != "Claude Code" || v[0].Code != f.match || v[0].Kind != KindOAuth {
		t.Fatalf("pending view %+v", v)
	}
	if s := e.status(f); s["status"] != StatusPending || s["redirect"] != "" {
		t.Fatalf("status before approve: %v", s)
	}
	// A reload of the page does not create a second request.
	e.authorizePage(f, nil)
	if n := len(e.b.Pending()); n != 1 {
		t.Fatalf("pending after reload: %d", n)
	}
	ag := e.approve(f.requestID)
	if ag.Auth != store.AuthOAuth || ag.Client != "Claude Code" {
		t.Fatalf("agent %+v", ag)
	}
	if len(e.b.Pending()) != 0 {
		t.Fatal("still pending after approve")
	}
	s := e.status(f)
	if s["status"] != StatusApproved {
		t.Fatalf("status %v", s)
	}
	q := codeFrom(t, s["redirect"])
	if q.Get("state") != f.state || q.Get("iss") != e.srv.URL || q.Get("code") == "" {
		t.Fatalf("redirect params %v", q)
	}
	code, tok := e.exchange(f, q.Get("code"), nil)
	if code != 200 || tok["token_type"] != "Bearer" || tok["agent_id"] != ag.ID {
		t.Fatalf("token %d %v", code, tok)
	}
	got, err := e.db.AgentByToken(ctx, tok["access_token"].(string))
	if err != nil || got.ID != ag.ID {
		t.Fatalf("access token lookup %+v %v", got, err)
	}
	// Replayed code fails.
	if code, m := e.exchange(f, q.Get("code"), nil); code != 400 || m["error"] != "invalid_grant" {
		t.Fatalf("replay %d %v", code, m)
	}
	// Refresh rotates.
	rt := tok["refresh_token"].(string)
	code, r2 := e.postForm(PathToken, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {rt}, "client_id": {f.clientID}})
	if code != 200 || r2["refresh_token"] == rt {
		t.Fatalf("refresh %d %v", code, r2)
	}
	if code, m := e.postForm(PathToken, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {rt}, "client_id": {f.clientID}}); code != 400 || m["error"] != "invalid_grant" {
		t.Fatalf("old refresh reused: %d %v", code, m)
	}
	// Revoke kills access and refresh.
	if err := e.db.RevokeAgent(ctx, ag.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.db.AgentByToken(ctx, r2["access_token"].(string)); err == nil {
		t.Fatal("access works after revoke")
	}
	if code, _ := e.postForm(PathToken, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {r2["refresh_token"].(string)}, "client_id": {f.clientID}}); code != 400 {
		t.Fatalf("refresh after revoke: %d", code)
	}
}

func TestPKCE_Failure(t *testing.T) {
	e := newEnv(t)
	f := e.startAuthorize("c")
	e.approve(f.requestID)
	q := codeFrom(t, e.status(f)["redirect"])
	code, m := e.exchange(f, q.Get("code"), func(v url.Values) { v.Set("code_verifier", "wrong-verifier-wrong-verifier-wrong-verifier-x") })
	if code != 400 || m["error"] != "invalid_grant" {
		t.Fatalf("bad verifier %d %v", code, m)
	}
	// The code was consumed by the failed attempt.
	if code, _ := e.exchange(f, q.Get("code"), nil); code != 400 {
		t.Fatalf("code reusable after PKCE failure: %d", code)
	}
}

func TestAuthorize_RequiresPKCE(t *testing.T) {
	e := newEnv(t)
	_, reg := e.register("c", redirect)
	f := flow{clientID: reg["client_id"].(string), state: "s"}
	f.verifier, f.challenge = verifier()
	for _, mod := range []func(url.Values){
		func(v url.Values) { v.Del("code_challenge") },
		func(v url.Values) { v.Set("code_challenge_method", "plain") },
	} {
		resp, err := e.cli.Get(e.authorizeURL(f, mod))
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		loc := resp.Header.Get("Location")
		if resp.StatusCode != http.StatusFound || !strings.Contains(loc, "error=invalid_request") {
			t.Fatalf("no PKCE: %d %q", resp.StatusCode, loc)
		}
	}
	if len(e.b.Pending()) != 0 {
		t.Fatal("request created without PKCE")
	}
}

func TestWrongRedirect(t *testing.T) {
	e := newEnv(t)
	// Registration only takes loopback http.
	for _, u := range []string{"https://evil.example/cb", "http://evil.example/cb", "http://127.0.0.1:1/cb#frag", "javascript:alert(1)"} {
		if code, _ := e.register("c", u); code != 400 {
			t.Fatalf("registered %q: %d", u, code)
		}
	}
	_, reg := e.register("c", redirect)
	f := flow{clientID: reg["client_id"].(string), state: "s"}
	f.verifier, f.challenge = verifier()
	resp, err := e.cli.Get(e.authorizeURL(f, func(v url.Values) { v.Set("redirect_uri", "http://127.0.0.1:5556/callback") }))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 400 || resp.Header.Get("Location") != "" {
		t.Fatalf("unregistered redirect: %d %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	// Token exchange with another redirect_uri fails.
	f2 := e.startAuthorize("c2")
	e.approve(f2.requestID)
	q := codeFrom(t, e.status(f2)["redirect"])
	if code, _ := e.exchange(f2, q.Get("code"), func(v url.Values) { v.Set("redirect_uri", "http://localhost:5555/callback") }); code != 400 {
		t.Fatalf("redirect mismatch accepted: %d", code)
	}
}

func TestExpiry(t *testing.T) {
	e := newEnv(t)
	f := e.startAuthorize("c")
	e.clock.Add(PendingTTL + time.Second)
	if len(e.b.Pending()) != 0 {
		t.Fatal("expired request still pending")
	}
	s := e.status(f)
	if s["status"] != StatusExpired || !strings.Contains(s["redirect"], "error=access_denied") {
		t.Fatalf("expired status %v", s)
	}
	if _, err := e.b.Approve(ctx, f.requestID, "x", false, []string{e.project}); !errors.Is(err, ErrNotPending) {
		t.Fatalf("approve expired: %v", err)
	}
	// Code expires 60 s after approval.
	f2 := e.startAuthorize("c2")
	e.approve(f2.requestID)
	q := codeFrom(t, e.status(f2)["redirect"])
	e.clock.Add(CodeTTL + time.Second)
	if code, _ := e.exchange(f2, q.Get("code"), nil); code != 400 {
		t.Fatalf("expired code accepted: %d", code)
	}
	assertAudit(t, e.db, "connect.expire")
}

func TestDeny(t *testing.T) {
	e := newEnv(t)
	f := e.startAuthorize("c")
	if err := e.b.Deny(f.requestID); err != nil {
		t.Fatal(err)
	}
	s := e.status(f)
	if s["status"] != StatusDenied || !strings.Contains(s["redirect"], "error=access_denied") || !strings.Contains(s["redirect"], "state=st-1") {
		t.Fatalf("deny status %v", s)
	}
	if err := e.b.Deny(f.requestID); !errors.Is(err, ErrNotPending) {
		t.Fatalf("double deny: %v", err)
	}
	if as, _ := e.db.ListAgents(ctx); len(as) != 0 {
		t.Fatalf("agent created on deny: %v", as)
	}
}

func TestPendingCap(t *testing.T) {
	e := newEnv(t)
	for i := 0; i < MaxPending; i++ {
		e.startAuthorize("c")
	}
	_, reg := e.register("c", redirect)
	f := flow{clientID: reg["client_id"].(string), state: "s"}
	f.verifier, f.challenge = verifier()
	resp, err := e.cli.Get(e.authorizeURL(f, nil))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("6th request: %d", resp.StatusCode)
	}
	if code, _ := e.postForm(PathDevice, url.Values{"client_name": {"d"}}); code != http.StatusTooManyRequests {
		t.Fatalf("device past cap: %d", code)
	}
}

func TestRegistrationRateLimit(t *testing.T) {
	e := newEnv(t)
	for i := 0; i < RegistrationsPerMinute; i++ {
		if code, _ := e.register("c", redirect); code != 201 {
			t.Fatalf("reg %d: %d", i, code)
		}
	}
	if code, _ := e.register("c", redirect); code != http.StatusTooManyRequests {
		t.Fatalf("over limit: %d", code)
	}
	e.clock.Add(time.Minute)
	if code, _ := e.register("c", redirect); code != 201 {
		t.Fatalf("after a minute: %d", code)
	}
}

func TestOriginCheck(t *testing.T) {
	e := newEnv(t)
	for _, p := range []string{PathServerMeta, PathResourceMetaMCP, PathAuthorizeStatus} {
		req, _ := http.NewRequest("GET", e.url(p), nil)
		req.Header.Set("Origin", "https://evil.example")
		resp, err := e.cli.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("%s foreign origin: %d", p, resp.StatusCode)
		}
	}
	req, _ := http.NewRequest("GET", e.url(PathServerMeta), nil)
	req.Header.Set("Origin", e.srv.URL)
	resp, err := e.cli.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("same origin: %d", resp.StatusCode)
	}
}

func TestClientNameUntrusted(t *testing.T) {
	e := newEnv(t)
	evil := "<script>alert(1)</script>\u202eevil" + strings.Repeat("x", 200)
	_, reg := e.register(evil, redirect)
	name := reg["client_name"].(string)
	if strings.ContainsRune(name, '\u202e') || len([]rune(name)) > MaxClientName {
		t.Fatalf("name not cleaned: %q", name)
	}
	f := flow{clientID: reg["client_id"].(string), state: "s"}
	f.verifier, f.challenge = verifier()
	page := e.authorizePage(f, nil)
	if strings.Contains(page, "<script>alert") {
		t.Fatal("client name not escaped")
	}
	if got := CleanClientName("  \n\t "); got != "Unknown client" {
		t.Fatalf("empty name: %q", got)
	}
}

func TestDeviceFlow(t *testing.T) {
	e := newEnv(t)
	code, d := e.postForm(PathDevice, url.Values{"client_name": {"Claude Desktop"}})
	if code != 200 || d["device_code"] == "" || d["user_code"] == "" {
		t.Fatalf("device start %d %v", code, d)
	}
	dc := d["device_code"].(string)
	poll := func() (int, map[string]any) {
		return e.postForm(PathToken, url.Values{"grant_type": {GrantDevice}, "device_code": {dc}})
	}
	if code, m := poll(); code != 400 || m["error"] != "authorization_pending" {
		t.Fatalf("pending poll %d %v", code, m)
	}
	v := e.b.Pending()
	if len(v) != 1 || v[0].Kind != KindDevice || v[0].Code != d["user_code"] {
		t.Fatalf("pending %+v", v)
	}
	ag, err := e.b.Approve(ctx, v[0].ID, "desktop", false, []string{e.project})
	if err != nil || ag.Auth != store.AuthDevice {
		t.Fatalf("approve %+v %v", ag, err)
	}
	code, tok := poll()
	if code != 200 || tok["agent_id"] != ag.ID {
		t.Fatalf("device token %d %v", code, tok)
	}
	if code, _ := poll(); code != 400 {
		t.Fatalf("device code reusable: %d", code)
	}
	// Device refresh tokens are bound to client_id "".
	if code, _ := e.postForm(PathToken, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {tok["refresh_token"].(string)}}); code != 200 {
		t.Fatalf("device refresh: %d", code)
	}
	// Denied device request.
	_, d2 := e.postForm(PathDevice, url.Values{"client_name": {"x"}})
	_ = e.b.Deny(e.b.Pending()[0].ID)
	if code, m := e.postForm(PathToken, url.Values{"grant_type": {GrantDevice}, "device_code": {d2["device_code"].(string)}}); code != 400 || m["error"] != "access_denied" {
		t.Fatalf("denied poll %d %v", code, m)
	}
	assertAudit(t, e.db, "connect.request")
	assertAudit(t, e.db, "oauth.token")
	assertAudit(t, e.db, "oauth.refresh")
}

func assertAudit(t *testing.T, db *store.DB, action string) {
	t.Helper()
	es, err := db.ListAudit(ctx, store.AuditFilter{Action: action, Limit: 10})
	if err != nil || len(es) == 0 {
		t.Fatalf("no %s audit row (err %v)", action, err)
	}
}

// An approval whose credentials are never claimed must not leave a live agent behind: a failed
// code redemption, or a code (or device approval) left unused past CodeTTL, revokes the agent.
func TestUnclaimedApprovalRevokesAgent(t *testing.T) {
	e := newEnv(t)
	live := func(id string) bool {
		_, err := e.db.AgentByID(ctx, id)
		return err == nil
	}

	// Failed redemption (PKCE).
	f := e.startAuthorize("c")
	ag := e.approve(f.requestID)
	q := codeFrom(t, e.status(f)["redirect"])
	e.exchange(f, q.Get("code"), func(v url.Values) { v.Set("code_verifier", strings.Repeat("w", 50)) })
	if live(ag.ID) {
		t.Fatal("agent still live after failed code redemption")
	}

	// Code never redeemed.
	f = e.startAuthorize("c")
	ag = e.approve(f.requestID)
	e.clock.Add(CodeTTL + time.Second)
	e.b.Sweep()
	if live(ag.ID) {
		t.Fatal("agent still live after its code expired unused")
	}

	// Device approval never polled.
	code, m := e.postForm(PathDevice, url.Values{"client_name": {"bridge"}})
	if code != 200 {
		t.Fatalf("device start %d %v", code, m)
	}
	v := e.b.Pending()
	ag = e.approve(v[len(v)-1].ID)
	e.clock.Add(CodeTTL + time.Second)
	e.b.Sweep()
	if live(ag.ID) {
		t.Fatal("agent still live after device approval went unclaimed")
	}
	if code, m := e.postForm(PathToken, url.Values{"grant_type": {GrantDevice}, "device_code": {m["device_code"].(string)}}); code == 200 {
		t.Fatalf("unclaimed device approval still redeemable: %v", m)
	}

	// A claimed approval is untouched by later sweeps.
	f = e.startAuthorize("c")
	ag = e.approve(f.requestID)
	q = codeFrom(t, e.status(f)["redirect"])
	if code, m := e.exchange(f, q.Get("code"), nil); code != 200 {
		t.Fatalf("exchange %d %v", code, m)
	}
	e.clock.Add(CodeTTL + time.Second)
	e.b.Sweep()
	if !live(ag.ID) {
		es, _ := e.db.ListAudit(ctx, store.AuditFilter{Limit: 50})
		for _, x := range es {
			t.Logf("%s %s %s %s %s", x.Actor, x.Action, x.Target, x.Result, x.Detail)
		}
		t.Fatalf("claimed agent %s revoked by sweep", ag.ID)
	}
	assertAudit(t, e.db, "connect.expire")
}

func TestRefreshReuseRevokesFamily(t *testing.T) {
	e := newEnv(t)
	f := e.startAuthorize("c")
	e.approve(f.requestID)
	q := codeFrom(t, e.status(f)["redirect"])
	_, tok := e.exchange(f, q.Get("code"), nil)
	refresh := func(rt string) (int, map[string]any) {
		return e.postForm(PathToken, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {rt}, "client_id": {f.clientID}})
	}
	code, rot := refresh(tok["refresh_token"].(string))
	if code != 200 {
		t.Fatalf("rotate %d %v", code, rot)
	}
	if code, m := refresh(tok["refresh_token"].(string)); code != 400 || m["error"] != "invalid_grant" {
		t.Fatalf("reuse %d %v", code, m)
	}
	if _, err := e.db.AgentByToken(ctx, rot["access_token"].(string)); err == nil {
		t.Fatal("rotated access token survived reuse")
	}
	if code, _ := refresh(rot["refresh_token"].(string)); code == 200 {
		t.Fatal("rotated refresh token survived reuse")
	}
	es, _ := e.db.ListAudit(ctx, store.AuditFilter{Action: "oauth.refresh", Limit: 10})
	found := false
	for _, x := range es {
		found = found || x.Result == "reuse"
	}
	if !found {
		t.Fatalf("no reuse audit row: %+v", es)
	}
}

// Status polling (which hands out the code) needs the cookie the authorize page set: another
// local process that learns the request id gets nothing.
func TestStatusRequiresPageCookie(t *testing.T) {
	e := newEnv(t)
	f := e.startAuthorize("c")
	e.approve(f.requestID)
	resp, err := http.Get(e.url(PathAuthorizeStatus + "?request=" + f.requestID))
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]string
	_ = json.NewDecoder(resp.Body).Decode(&m)
	resp.Body.Close()
	if resp.StatusCode != 404 || m["redirect"] != "" {
		t.Fatalf("status without cookie: %d %v", resp.StatusCode, m)
	}
	// Wrong cookie value: same.
	req, _ := http.NewRequest("GET", e.url(PathAuthorizeStatus+"?request="+f.requestID), nil)
	req.AddCookie(&http.Cookie{Name: "ph_authz_" + f.requestID, Value: "guess"})
	resp, _ = http.DefaultClient.Do(req)
	resp.Body.Close()
	if resp.StatusCode != 404 {
		t.Fatalf("status with wrong cookie: %d", resp.StatusCode)
	}
	// The page's own browser (cookie jar) still gets the redirect, and the code works.
	q := codeFrom(t, e.status(f)["redirect"])
	if code, m := e.exchange(f, q.Get("code"), nil); code != 200 {
		t.Fatalf("exchange %d %v", code, m)
	}
	// The cookie is HttpOnly, SameSite=Strict, scoped to /oauth.
	resp, _ = http.Get(e.authorizeURL(e.startAuthorizeFlow("d"), nil))
	resp.Body.Close()
	var ck *http.Cookie
	for _, c := range resp.Cookies() {
		if strings.HasPrefix(c.Name, "ph_authz_") {
			ck = c
		}
	}
	if ck == nil || !ck.HttpOnly || ck.SameSite != http.SameSiteStrictMode || ck.Path != "/oauth" {
		t.Fatalf("cookie %+v", ck)
	}
}

// Replaying the authorize URL from another client (no cookie jar) reuses the open request but
// does not hand out its status cookie, so it cannot read the code.
func TestReplayedAuthorizeGetsNoStatusCookie(t *testing.T) {
	e := newEnv(t)
	f := e.startAuthorize("c")
	resp, err := http.Get(e.authorizeURL(f, nil))
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if m := reqIDRe.FindSubmatch(body); m == nil || string(m[1]) != f.requestID {
		t.Fatalf("replay did not reuse the request: %s", body)
	}
	for _, c := range resp.Cookies() {
		if strings.HasPrefix(c.Name, "ph_authz_") {
			t.Fatalf("replay got status cookie %s", c.Name)
		}
	}
	e.approve(f.requestID)
	resp, _ = http.Get(e.url(PathAuthorizeStatus + "?request=" + f.requestID))
	resp.Body.Close()
	if resp.StatusCode != 404 {
		t.Fatalf("status without cookie: %d", resp.StatusCode)
	}
	// The original browser still gets the redirect.
	if r := e.status(f)["redirect"]; !strings.Contains(r, "code=") {
		t.Fatalf("original browser: %q", r)
	}
}

// startAuthorizeFlow registers a client and returns its flow without opening the page.
func (e *env) startAuthorizeFlow(name string) flow {
	e.t.Helper()
	_, reg := e.register(name, redirect)
	f := flow{clientID: reg["client_id"].(string), state: "s"}
	f.verifier, f.challenge = verifier()
	return f
}

func TestDeviceRateLimitAndSlowDown(t *testing.T) {
	e := newEnv(t)
	start := func() (int, map[string]any) { return e.postForm(PathDevice, url.Values{"client_name": {"b"}}) }
	code, m := start()
	if code != 200 {
		t.Fatalf("start %d %v", code, m)
	}
	dc := m["device_code"].(string)
	poll := func() string {
		_, m := e.postForm(PathToken, url.Values{"grant_type": {GrantDevice}, "device_code": {dc}})
		s, _ := m["error"].(string)
		return s
	}
	if got := poll(); got != "authorization_pending" {
		t.Fatal(got)
	}
	if got := poll(); got != "slow_down" {
		t.Fatalf("fast poll: %s", got)
	}
	e.clock.Add(DeviceInterval)
	if got := poll(); got != "authorization_pending" {
		t.Fatalf("after interval: %s", got)
	}
	// 10 device requests per minute, even when each is answered at once.
	for _, v := range e.b.Pending() {
		_ = e.b.Deny(v.ID)
	}
	for i := 1; i < RegistrationsPerMinute; i++ {
		code, m := start()
		if code != 200 {
			t.Fatalf("start %d: %d %v", i, code, m)
		}
		for _, v := range e.b.Pending() {
			_ = e.b.Deny(v.ID)
		}
	}
	if code, m := start(); code != 429 {
		t.Fatalf("11th device request: %d %v", code, m)
	}
	e.clock.Add(time.Minute)
	if code, _ := start(); code != 200 {
		t.Fatalf("after a minute: %d", code)
	}
}

// The process behind a request is recorded for the dialog: the device requester itself, and
// for OAuth the process that registered the client (the browser opens the page).
func TestRequestProcessInfo(t *testing.T) {
	e := newEnv(t)
	n := 0
	e.b.d.Identify = func(*http.Request) (peerproc.Info, error) {
		n++
		return peerproc.Info{PID: 100 + n, Path: "/Applications/Claude.app/Contents/MacOS/Claude", App: "/Applications/Claude.app", TeamID: "TEAM", Trust: peerproc.TrustDeveloperID}, nil
	}
	f := e.startAuthorize("c") // register: n=1
	v := e.b.Pending()
	if len(v) != 1 || v[0].Process == nil || v[0].Process.PID != 101 || v[0].Process.App != "/Applications/Claude.app" {
		t.Fatalf("oauth process %+v", v)
	}
	_ = e.b.Deny(f.requestID)
	e.postForm(PathDevice, url.Values{"client_name": {"b"}}) // n=2
	v = e.b.Pending()
	if len(v) != 1 || v[0].Process == nil || v[0].Process.PID != 102 {
		t.Fatalf("device process %+v", v)
	}
	// Unknown process: null, and the request still works.
	e.b.d.Identify = func(*http.Request) (peerproc.Info, error) { return peerproc.Info{}, peerproc.ErrUnknown }
	_ = e.b.Deny(v[0].ID)
	e.postForm(PathDevice, url.Values{"client_name": {"b"}})
	v = e.b.Pending()
	if len(v) != 1 || v[0].Process != nil {
		t.Fatalf("unknown process %+v", v)
	}
	b, _ := json.Marshal(v[0])
	if !strings.Contains(string(b), `"process":null`) {
		t.Fatalf("json %s", b)
	}
}

// Redirect URIs: only exact loopback http URIs, matched exactly at authorize and token time.
func TestRedirectEdgeCases(t *testing.T) {
	e := newEnv(t)
	for _, u := range []string{
		"http://127.0.0.1@evil.example/cb",
		"http://localhost.evil.example/cb",
		"http://[::1]:x/cb",
		"http://evil.example/cb",
		"https://127.0.0.1/cb",
		"http://127.0.0.1:5555/cb#frag",
		"http://user:pw@127.0.0.1:5555/cb",
	} {
		if code, m := e.register("c", u); code != 400 {
			t.Errorf("%s accepted: %d %v", u, code, m)
		}
	}
	for _, u := range []string{"http://127.0.0.1:5555/cb", "http://localhost:5555/cb", "http://[::1]:5555/cb"} {
		if code, m := e.register("c", u); code != 201 {
			t.Errorf("%s refused: %d %v", u, code, m)
		}
	}
	// Port or path mismatch at authorize time: an error page, never a redirect.
	f := e.startAuthorizeFlow("c")
	for _, bad := range []string{"http://127.0.0.1:5556/callback", "http://127.0.0.1:5555/callback/x", "http://127.0.0.1:5555/Callback"} {
		resp, err := e.cli.Get(e.authorizeURL(f, func(v url.Values) { v.Set("redirect_uri", bad) }))
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != 400 || resp.Header.Get("Location") != "" {
			t.Errorf("authorize with %s: %d %q", bad, resp.StatusCode, resp.Header.Get("Location"))
		}
	}
	// Mismatch at token time.
	f = e.startAuthorize("c")
	e.approve(f.requestID)
	q := codeFrom(t, e.status(f)["redirect"])
	if code, m := e.exchange(f, q.Get("code"), func(v url.Values) { v.Set("redirect_uri", "http://127.0.0.1:5556/callback") }); code != 400 || m["error"] != "invalid_grant" {
		t.Fatalf("token redirect mismatch: %d %v", code, m)
	}
}
