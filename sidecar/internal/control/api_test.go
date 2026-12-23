package control

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"go.mau.fi/whatsmeow/types"

	"github.com/furkanmeclis/pigeonhole/sidecar/internal/gate"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/limits"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/model"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/monitor"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/oauth"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/store"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/wa"
)

const testToken = "0123456789abcdef0123456789abcdef-control"

type fakeWA struct {
	mu      sync.Mutex
	state   wa.State
	qr      chan string
	cbs     []func(wa.State)
	groups  []wa.GroupInfo
	numbers map[string]types.JID
	names   map[string]string
	starts  int
	logouts int
	phone   string
}

func newFakeWA() *fakeWA {
	return &fakeWA{qr: make(chan string, 1), numbers: map[string]types.JID{}, names: map[string]string{}}
}

func (f *fakeWA) Start(context.Context) error {
	f.mu.Lock()
	f.starts++
	f.mu.Unlock()
	f.set(wa.Connecting)
	return nil
}
func (f *fakeWA) State() wa.State {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.state
}
func (f *fakeWA) QR() <-chan string { return f.qr }
func (f *fakeWA) Logout(context.Context) error {
	f.mu.Lock()
	f.logouts++
	f.mu.Unlock()
	f.set(wa.LoggedOut)
	return nil
}
func (f *fakeWA) Groups(context.Context) ([]wa.GroupInfo, error) { return f.groups, nil }
func (f *fakeWA) CheckNumber(_ context.Context, e164 string) (types.JID, error) {
	j, ok := f.numbers[e164]
	if !ok {
		return types.JID{}, wa.ErrNotOnWhatsApp
	}
	return j, nil
}
func (f *fakeWA) CheckUsername(_ context.Context, username, key string) (types.JID, string, error) {
	u := strings.TrimPrefix(username, "@")
	if u == "keyed.user" && key != "1234" {
		return types.JID{}, "", wa.ErrUsernameKey
	}
	j, ok := f.numbers["@"+u]
	if !ok {
		return types.JID{}, "", wa.ErrUsernameNotFound
	}
	return j, u, nil
}
func (f *fakeWA) OnState(fn func(wa.State)) {
	f.mu.Lock()
	f.cbs = append(f.cbs, fn)
	f.mu.Unlock()
}
func (f *fakeWA) OwnPhone() string { return f.phone }
func (f *fakeWA) ContactName(_ context.Context, j types.JID) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.names[j.String()]
}
func (f *fakeWA) set(s wa.State) {
	f.mu.Lock()
	f.state = s
	cbs := append(([]func(wa.State))(nil), f.cbs...)
	f.mu.Unlock()
	for _, cb := range cbs {
		cb(s)
	}
}

type apiEnv struct {
	t   *testing.T
	db  *store.DB
	wa  *fakeWA
	g   *gate.Gate
	hub *monitor.Hub
	lim *limits.Limiter
	api *API
	srv *httptest.Server
	// broker is the OAuth connect broker; oauthSrv serves its endpoints (the MCP listener side).
	broker   *oauth.Broker
	oauthSrv *httptest.Server
}

func newAPIEnv(t *testing.T) *apiEnv {
	t.Helper()
	ctx := context.Background()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	e := &apiEnv{t: t, db: db, wa: newFakeWA(), hub: monitor.New(nil), lim: limits.New(limits.DefaultConfig(), nil)}
	e.g = gate.New(db.MembershipIndex, gate.StoreResolver(db.PNForLID))
	if err := e.g.Reload(ctx); err != nil {
		t.Fatal(err)
	}
	e.broker = oauth.New(oauth.Deps{Store: db, Log: zerolog.Nop()})
	om := http.NewServeMux()
	e.broker.Routes(om)
	e.oauthSrv = httptest.NewServer(om)
	t.Cleanup(e.oauthSrv.Close)
	e.api = New(Deps{
		Store: db, WA: e.wa, Gate: e.g, Hub: e.hub, Limiter: e.lim, Connect: e.broker,
		Dropped: func() uint64 { return 7 }, Token: testToken, Version: "test",
		Log: zerolog.Nop(), Heartbeat: 50 * time.Millisecond, MonitorPoll: 20 * time.Millisecond,
	})
	t.Cleanup(e.api.Close)
	e.srv = httptest.NewServer(e.api)
	t.Cleanup(e.srv.Close)
	return e
}

func (e *apiEnv) req(method, path string, body any, hdr map[string]string) (int, []byte) {
	e.t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	r, err := http.NewRequest(method, e.srv.URL+path, rd)
	if err != nil {
		e.t.Fatal(err)
	}
	r.Header.Set("X-Control-Token", testToken)
	for k, v := range hdr {
		if k == "Host" {
			r.Host = v
			continue
		}
		if v == "" {
			r.Header.Del(k)
			continue
		}
		r.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(r)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, b
}

func (e *apiEnv) ok(method, path string, body, out any) {
	e.t.Helper()
	code, b := e.req(method, path, body, nil)
	if code/100 != 2 {
		e.t.Fatalf("%s %s: %d %s", method, path, code, b)
	}
	if out != nil {
		if err := json.Unmarshal(b, out); err != nil {
			e.t.Fatalf("%s %s: decode %v: %s", method, path, err, b)
		}
	}
}

func (e *apiEnv) lastAudit(action string) store.Entry {
	e.t.Helper()
	es, err := e.db.ListAudit(context.Background(), store.AuditFilter{Action: action, Limit: 1})
	if err != nil || len(es) == 0 {
		e.t.Fatalf("no audit for %q (err=%v)", action, err)
	}
	return es[0]
}

func TestAPI_TokenRequired(t *testing.T) {
	e := newAPIEnv(t)
	for _, tok := range []string{"", "wrong", testToken + "x"} {
		code, b := e.req("GET", "/api/status", nil, map[string]string{"X-Control-Token": tok})
		if code != http.StatusUnauthorized || !strings.Contains(string(b), `"error"`) {
			t.Fatalf("token %q: %d %s", tok, code, b)
		}
	}
	var st map[string]any
	e.ok("GET", "/api/status", nil, &st)
	if st["state"] != "disconnected" || st["version"] != "test" || st["dropped"].(float64) != 7 || st["kill"] != false || st["risk_ack"] != false {
		t.Fatalf("status %v", st)
	}
}

func TestAPI_HostHeaderRebindingRejected(t *testing.T) {
	e := newAPIEnv(t)
	port := e.srv.Listener.Addr().(*net.TCPAddr).Port
	for _, h := range []string{"evil.example:" + strconv.Itoa(port), "127.0.0.1:1", "localhost"} {
		code, _ := e.req("GET", "/api/status", nil, map[string]string{"Host": h})
		if code != http.StatusForbidden {
			t.Fatalf("host %q: %d", h, code)
		}
	}
	code, _ := e.req("GET", "/api/status", nil, map[string]string{"Host": "localhost:" + strconv.Itoa(port)})
	if code != http.StatusOK {
		t.Fatalf("localhost:port: %d", code)
	}
}

func TestAPI_OriginRejected(t *testing.T) {
	e := newAPIEnv(t)
	code, _ := e.req("GET", "/api/status", nil, map[string]string{"Origin": "https://evil.example"})
	if code != http.StatusForbidden {
		t.Fatalf("evil origin: %d", code)
	}
	for _, o := range []string{"tauri://localhost", "http://tauri.localhost", "http://localhost:1420"} {
		code, _ := e.req("GET", "/api/status", nil, map[string]string{"Origin": o})
		if code != http.StatusOK {
			t.Fatalf("origin %q: %d", o, code)
		}
	}
	// CORS preflight from an allowed origin succeeds without a token.
	code, _ = e.req("OPTIONS", "/api/status", nil, map[string]string{"Origin": "tauri://localhost", "X-Control-Token": "", "Access-Control-Request-Method": "GET"})
	if code != http.StatusNoContent {
		t.Fatalf("preflight: %d", code)
	}
}

func TestAPI_RemoveMemberClosesMonitorsAndReloadsGate(t *testing.T) {
	e := newAPIEnv(t)
	ctx := context.Background()
	chat := types.NewJID("905321111111", types.DefaultUserServer)
	e.wa.numbers["+905321111111"] = chat
	var p struct{ ID string }
	e.ok("POST", "/api/projects", map[string]any{"name": "Alpha", "color": "#f00", "notes": "n"}, &p)
	e.ok("POST", "/api/projects/"+p.ID+"/members", map[string]any{"kind": "contact", "phone": "+905321111111", "name": "Ali"}, nil)
	if got := e.g.Projects(ctx, chat); len(got) != 1 || got[0] != p.ID {
		t.Fatalf("gate after add: %v", got)
	}
	ms, _ := e.db.ListMembers(ctx, p.ID)
	if len(ms) != 1 || ms[0].JID != chat.String() || ms[0].DisplayName != "Ali" || ms[0].PN != "+905321111111" {
		t.Fatalf("members %+v", ms)
	}
	mid := e.hub.Open("agent1", p.ID)
	var res struct {
		OrphanedDeleted bool `json:"orphaned_deleted"`
	}
	e.ok("DELETE", "/api/projects/"+p.ID+"/members/"+chat.String(), nil, &res)
	if !res.OrphanedDeleted {
		t.Fatal("want orphaned_deleted")
	}
	if got := e.g.Projects(ctx, chat); len(got) != 0 {
		t.Fatalf("gate not reloaded: %v", got)
	}
	for _, m := range e.hub.Active() {
		if m.ID == mid {
			t.Fatal("monitor still open")
		}
	}
	if a := e.lastAudit("member.remove"); a.Actor != "kullanıcı" || a.Result != "ok" {
		t.Fatalf("audit %+v", a)
	}
	// unknown number and group not joined are rejected
	if code, _ := e.req("POST", "/api/projects/"+p.ID+"/members", map[string]any{"kind": "contact", "phone": "+900"}, nil); code != http.StatusBadRequest {
		t.Fatalf("unknown number: %d", code)
	}
	if code, _ := e.req("POST", "/api/projects/"+p.ID+"/members", map[string]any{"kind": "group", "jid": "1203@g.us"}, nil); code != http.StatusBadRequest {
		t.Fatalf("unjoined group: %d", code)
	}
	e.wa.groups = []wa.GroupInfo{{JID: "1203@g.us", Name: "Team", Participants: 3}}
	e.ok("POST", "/api/projects/"+p.ID+"/members", map[string]any{"kind": "group", "jid": "1203@g.us"}, nil)
	var ps []struct {
		ID       string
		Archived bool
		Members  []struct {
			JID         string `json:"jid"`
			DisplayName string `json:"display_name"`
		}
	}
	e.ok("GET", "/api/projects", nil, &ps)
	if len(ps) != 1 || len(ps[0].Members) != 1 || ps[0].Members[0].DisplayName != "Team" {
		t.Fatalf("projects %+v", ps)
	}
}

func TestAPI_ArchiveClosesMonitors(t *testing.T) {
	e := newAPIEnv(t)
	var p struct{ ID string }
	e.ok("POST", "/api/projects", map[string]any{"name": "A"}, &p)
	e.hub.Open("a", p.ID)
	e.ok("POST", "/api/projects/"+p.ID+"/archive", nil, nil)
	if len(e.hub.Active()) != 0 {
		t.Fatal("monitor still open after archive")
	}
	e.ok("POST", "/api/projects/"+p.ID+"/unarchive", nil, nil)
	ps, _ := e.db.ListProjects(context.Background(), false)
	if len(ps) != 1 {
		t.Fatalf("unarchive: %+v", ps)
	}
	if code, _ := e.req("POST", "/api/projects/nope/archive", nil, nil); code != http.StatusNotFound {
		t.Fatalf("missing project: %d", code)
	}
}

func TestAPI_KillSwitchAudited(t *testing.T) {
	e := newAPIEnv(t)
	e.ok("POST", "/api/kill", map[string]any{"on": true}, nil)
	if !e.lim.Killed() {
		t.Fatal("limiter not killed")
	}
	if v, _, _ := e.db.GetSetting(context.Background(), "kill_switch"); v != "1" {
		t.Fatalf("kill_switch setting %q", v)
	}
	a := e.lastAudit("kill_switch")
	if a.Actor != "kullanıcı" || a.Detail != "on" {
		t.Fatalf("audit %+v", a)
	}
	var st map[string]any
	e.ok("GET", "/api/status", nil, &st)
	if st["kill"] != true {
		t.Fatalf("status %v", st)
	}
	e.ok("POST", "/api/kill", map[string]any{"on": false}, nil)
	if e.lim.Killed() {
		t.Fatal("still killed")
	}
	if code, _ := e.req("POST", "/api/kill", map[string]any{}, nil); code != http.StatusBadRequest {
		t.Fatalf("missing on: %d", code)
	}
}

func TestAPI_CreateAgentReturnsTokenOnce(t *testing.T) {
	e := newAPIEnv(t)
	var p struct{ ID string }
	e.ok("POST", "/api/projects", map[string]any{"name": "A"}, &p)
	var cr struct {
		Agent struct {
			ID         string   `json:"id"`
			Name       string   `json:"name"`
			ProjectIDs []string `json:"project_ids"`
			CanWrite   bool     `json:"can_write"`
		} `json:"agent"`
		Token string `json:"token"`
	}
	e.ok("POST", "/api/agents", map[string]any{"name": "claude", "project_ids": []string{p.ID, p.ID}, "can_write": true}, &cr)
	if !strings.HasPrefix(cr.Token, "wag_") || cr.Agent.ID == "" || !cr.Agent.CanWrite || len(cr.Agent.ProjectIDs) != 1 {
		t.Fatalf("create %+v", cr)
	}
	if _, err := e.db.AgentByToken(context.Background(), cr.Token); err != nil {
		t.Fatal(err)
	}
	_, b := e.req("GET", "/api/agents", nil, nil)
	if strings.Contains(string(b), cr.Token) || strings.Contains(string(b), "token") {
		t.Fatalf("list leaks token: %s", b)
	}
	if !strings.Contains(string(b), cr.Agent.ID) {
		t.Fatalf("list misses agent: %s", b)
	}
	if a := e.lastAudit("agent.create"); strings.Contains(a.Detail, cr.Token) || a.Actor != "kullanıcı" {
		t.Fatalf("audit %+v", a)
	}
	for _, bad := range []map[string]any{{"name": "", "project_ids": []string{p.ID}}, {"name": "x", "project_ids": []string{"nope"}}} {
		if code, _ := e.req("POST", "/api/agents", bad, nil); code != http.StatusBadRequest {
			t.Fatalf("bad agent %v: %d", bad, code)
		}
	}
}

func TestAPI_RevokeClosesMonitors(t *testing.T) {
	e := newAPIEnv(t)
	ctx := context.Background()
	p, _ := e.db.CreateProject(ctx, "A", "")
	ag, tok, _ := e.db.CreateAgent(ctx, "x", false, []string{p.ID})
	e.hub.Open(ag.ID, p.ID)
	e.hub.Open("other", p.ID)
	e.ok("POST", "/api/agents/"+ag.ID+"/revoke", nil, nil)
	if _, err := e.db.AgentByToken(ctx, tok); err != store.ErrRevoked {
		t.Fatalf("not revoked: %v", err)
	}
	act := e.hub.Active()
	if len(act) != 1 || act[0].AgentID != "other" {
		t.Fatalf("monitors %+v", act)
	}
	if code, _ := e.req("POST", "/api/agents/nope/revoke", nil, nil); code != http.StatusNotFound {
		t.Fatalf("missing agent: %d", code)
	}
}

func TestAPI_SettingsClamp(t *testing.T) {
	e := newAPIEnv(t)
	e.ok("PUT", "/api/settings", map[string]any{
		"limits_agent_per_min": 0, "limits_agent_per_hour": 100000, "limits_chat_per_hour": 30,
		"limits_account_per_day": -5, "retention_messages_days": 1000, "retention_audit_days": 1,
	}, nil)
	var s map[string]any
	e.ok("GET", "/api/settings", nil, &s)
	want := map[string]float64{"limits_agent_per_min": 1, "limits_agent_per_hour": 120, "limits_chat_per_hour": 30,
		"limits_account_per_day": 1, "retention_messages_days": 365, "retention_audit_days": 7}
	for k, v := range want {
		if s[k] != v {
			t.Errorf("%s=%v want %v", k, s[k], v)
		}
	}
	// applied live: chat limit 30 lets 30 sends through to one chat; account/day=1 blocks the 2nd
	if err := e.lim.Allow("a", "c"); err != nil {
		t.Fatal(err)
	}
	if err := e.lim.Allow("b", "d"); err == nil {
		t.Fatal("account_per_day=1 not applied")
	}
	if a := e.lastAudit("settings.update"); a.Actor != "kullanıcı" {
		t.Fatalf("audit %+v", a)
	}
}

func TestAPI_SettingsUnknownKey400(t *testing.T) {
	e := newAPIEnv(t)
	for _, body := range []map[string]any{{"mcp_port": 1}, {"kill_switch": 0}, {"limits_chat_per_hour": "x"}, {"limits_chat_per_hour": 5, "retention_running": 1},
		{"ui_locale": "de"}, {"ui_theme": 1}, {"ui_theme": "blue", "limits_chat_per_hour": 5}, {"limits_agent_per_min": "dark"}} {
		if code, _ := e.req("PUT", "/api/settings", body, nil); code != http.StatusBadRequest {
			t.Fatalf("%v: %d", body, code)
		}
	}
	// nothing partially applied
	if _, ok, _ := e.db.GetSetting(context.Background(), "limits_chat_per_hour"); ok {
		t.Fatal("partial apply")
	}
}

func TestAPI_EventsSSEReceivesAudit(t *testing.T) {
	e := newAPIEnv(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	r, _ := http.NewRequestWithContext(ctx, "GET", e.srv.URL+"/api/events", nil)
	r.Header.Set("X-Control-Token", testToken)
	resp, err := http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		t.Fatalf("content-type %q", ct)
	}
	lines := make(chan string, 100)
	go func() {
		sc := bufio.NewScanner(resp.Body)
		for sc.Scan() {
			lines <- sc.Text()
		}
		close(lines)
	}()
	// first event is the current state
	waitFor(t, lines, "event: state")
	e.ok("POST", "/api/kill", map[string]any{"on": true}, nil)
	waitFor(t, lines, "event: audit")
	if d := waitFor(t, lines, "data: "); !strings.Contains(d, "kill_switch") {
		t.Fatalf("audit data %q", d)
	}
	e.wa.set(wa.WaitingQR)
	waitFor(t, lines, "event: state")
	if d := waitFor(t, lines, "data: "); !strings.Contains(d, "waiting_qr") {
		t.Fatalf("state data %q", d)
	}
	e.hub.Open("a", "p")
	waitFor(t, lines, "event: monitors")
	waitFor(t, lines, ": heartbeat")
}

func TestAPI_QRStream(t *testing.T) {
	e := newAPIEnv(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	r, _ := http.NewRequestWithContext(ctx, "GET", e.srv.URL+"/api/qr", nil)
	r.Header.Set("X-Control-Token", testToken)
	resp, err := http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	lines := make(chan string, 100)
	go func() {
		sc := bufio.NewScanner(resp.Body)
		for sc.Scan() {
			lines <- sc.Text()
		}
		close(lines)
	}()
	waitFor(t, lines, "event: state")
	e.wa.qr <- "CODE1"
	e.wa.set(wa.WaitingQR)
	waitFor(t, lines, "event: qr")
	if d := waitFor(t, lines, "data: "); !strings.Contains(d, "CODE1") {
		t.Fatalf("qr data %q", d)
	}
	e.wa.set(wa.Connected)
	for l := range lines { // stream must end after Connected
		_ = l
	}
}

func TestAPI_ConnectLogoutRiskAck(t *testing.T) {
	e := newAPIEnv(t)
	e.ok("POST", "/api/connect", nil, nil)
	if e.wa.starts != 1 {
		t.Fatalf("starts=%d", e.wa.starts)
	}
	e.ok("POST", "/api/connect", nil, nil) // already connecting: no second Start
	if e.wa.starts != 1 {
		t.Fatalf("starts=%d", e.wa.starts)
	}
	e.ok("POST", "/api/logout", nil, nil)
	if e.wa.logouts != 1 {
		t.Fatal("no logout")
	}
	e.ok("POST", "/api/risk-ack", nil, nil)
	var st map[string]any
	e.ok("GET", "/api/status", nil, &st)
	if st["risk_ack"] != true {
		t.Fatalf("status %v", st)
	}
	var au []map[string]any
	e.ok("GET", "/api/audit?limit=2&actor=kullan%C4%B1c%C4%B1", nil, &au)
	if len(au) != 2 || au[0]["action"] != "risk_ack" {
		t.Fatalf("audit %v", au)
	}
}

func waitFor(t *testing.T, lines <-chan string, prefix string) string {
	t.Helper()
	timeout := time.After(3 * time.Second)
	for {
		select {
		case l, ok := <-lines:
			if !ok {
				t.Fatalf("stream ended waiting for %q", prefix)
			}
			if strings.HasPrefix(l, prefix) {
				return l
			}
		case <-timeout:
			t.Fatalf("timeout waiting for %q", prefix)
		}
	}
}

func TestAPI_StateCoalescedLatestWins(t *testing.T) {
	e := newAPIEnv(t)
	// Many states pushed faster than they are consumed: the last one must be reported.
	for i := 0; i < 1000; i++ {
		e.api.pushState(wa.Connecting)
		e.api.pushState(wa.WaitingQR)
	}
	e.api.pushState(wa.Connected)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		e.api.mu.Lock()
		since := e.api.connectedSince
		e.api.mu.Unlock()
		if since != nil {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("latest state (connected) was lost")
}

func TestAPI_UISettings(t *testing.T) {
	e := newAPIEnv(t)
	var s map[string]any
	e.ok("GET", "/api/settings", nil, &s)
	if s["ui_locale"] != "system" || s["ui_theme"] != "system" {
		t.Fatalf("defaults %v", s)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	r, _ := http.NewRequestWithContext(ctx, "GET", e.srv.URL+"/api/events", nil)
	r.Header.Set("X-Control-Token", testToken)
	resp, err := http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	lines := make(chan string, 100)
	go func() {
		sc := bufio.NewScanner(resp.Body)
		for sc.Scan() {
			lines <- sc.Text()
		}
		close(lines)
	}()
	waitFor(t, lines, "event: state")
	for _, loc := range []string{"tr", "en", "system"} {
		for _, th := range []string{"dark", "light", "system"} {
			e.ok("PUT", "/api/settings", map[string]any{"ui_locale": loc, "ui_theme": th}, &s)
			if s["ui_locale"] != loc || s["ui_theme"] != th {
				t.Fatalf("put %s/%s: %v", loc, th, s)
			}
			waitFor(t, lines, "event: settings")
			d := waitFor(t, lines, "data: ")
			if !strings.Contains(d, `"ui_locale":"`+loc+`"`) || !strings.Contains(d, `"ui_theme":"`+th+`"`) {
				t.Fatalf("settings event %q", d)
			}
		}
	}
	// a stored garbage value reads back as the default
	if err := e.db.SetSetting(context.Background(), "ui_theme", "neon"); err != nil {
		t.Fatal(err)
	}
	e.ok("GET", "/api/settings", nil, &s)
	if s["ui_theme"] != "system" {
		t.Fatalf("garbage not defaulted: %v", s)
	}
}

func TestAPI_StatusMCPPort(t *testing.T) {
	e := newAPIEnv(t)
	var st map[string]any
	e.ok("GET", "/api/status", nil, &st)
	if st["mcp_port"] != float64(0) {
		t.Fatalf("unset mcp_port %v", st["mcp_port"])
	}
	e.api.SetMCPPort(47821)
	e.ok("GET", "/api/status", nil, &st)
	if st["mcp_port"] != float64(47821) {
		t.Fatalf("mcp_port %v", st["mcp_port"])
	}
}

func TestAPI_CheckNumberName(t *testing.T) {
	e := newAPIEnv(t)
	j := types.NewJID("905550000011", types.DefaultUserServer)
	e.wa.numbers["+905550000011"] = j
	e.wa.names[j.String()] = "Ayşe Demo"
	var out map[string]string
	e.ok("POST", "/api/check-number", map[string]string{"phone": "+905550000011"}, &out)
	if out["jid"] != j.String() || out["pn"] != "+905550000011" || out["name"] != "Ayşe Demo" {
		t.Fatalf("check-number %v", out)
	}
	if code, _ := e.req("POST", "/api/check-number", map[string]string{"phone": "+905550000099"}, nil); code != http.StatusBadRequest {
		t.Fatalf("unknown number: %d", code)
	}
}

// A contact found by username whose number is hidden is added by LID, and stays one contact when
// the number becomes known.
func TestAPI_AddByUsername(t *testing.T) {
	e := newAPIEnv(t)
	ctx := context.Background()
	lid := types.NewJID("100000000000011", types.HiddenUserServer)
	pn := types.NewJID("905550000011", types.DefaultUserServer)
	e.wa.numbers["@demo.user"], e.wa.numbers["@keyed.user"] = lid, lid
	e.wa.numbers["+905550000011"] = pn

	var out map[string]string
	e.ok("POST", "/api/check-username", map[string]string{"username": "@demo.user"}, &out)
	if out["jid"] != lid.String() || out["pn"] != "" || out["username"] != "demo.user" || out["name"] != "@demo.user" {
		t.Fatalf("check-username %v", out)
	}
	for _, body := range []map[string]string{{"username": "nobody.here"}, {"username": "keyed.user"}, {"username": "keyed.user", "key": "0000"}} {
		if code, _ := e.req("POST", "/api/check-username", body, nil); code != http.StatusBadRequest {
			t.Fatalf("%v: %d", body, code)
		}
	}
	e.ok("POST", "/api/check-username", map[string]string{"username": "keyed.user", "key": "1234"}, &out)

	if got := e.g.Projects(ctx, lid); len(got) != 0 {
		t.Fatalf("allowed before it was added: %v", got)
	}
	var p1, p2 projectJSON
	e.ok("POST", "/api/projects", map[string]string{"name": "One"}, &p1)
	e.ok("POST", "/api/projects", map[string]string{"name": "Two"}, &p2)
	var m memberJSON
	e.ok("POST", "/api/projects/"+p1.ID+"/members", map[string]any{"kind": "contact", "username": "demo.user", "name": "Demo"}, &m)
	if m.JID != lid.String() || m.PN != "" || m.Username != "demo.user" {
		t.Fatalf("member %+v", m)
	}
	if got := e.g.Projects(ctx, lid); len(got) != 1 || got[0] != p1.ID {
		t.Fatalf("gate after add: %v", got)
	}

	// The number becomes known; adding it elsewhere reuses the same chat.
	if err := e.db.PutLIDMapping(ctx, lid.String(), pn.String()); err != nil {
		t.Fatal(err)
	}
	e.ok("POST", "/api/projects/"+p2.ID+"/members", map[string]any{"kind": "contact", "phone": "+905550000011"}, &m)
	if m.JID != lid.String() || m.PN != "+905550000011" {
		t.Fatalf("second member %+v", m)
	}
	if got := e.g.Projects(ctx, pn); len(got) != 2 {
		t.Fatalf("gate by number: %v", got)
	}
	e.ok("DELETE", "/api/projects/"+p1.ID+"/members/"+lid.String(), nil, nil)
	e.ok("DELETE", "/api/projects/"+p2.ID+"/members/"+lid.String(), nil, nil)
	if got := append(e.g.Projects(ctx, pn), e.g.Projects(ctx, lid)...); len(got) != 0 {
		t.Fatalf("still allowed after removal: %v", got)
	}
}

func TestAPI_LimitsUsage(t *testing.T) {
	e := newAPIEnv(t)
	if code, _ := e.req("GET", "/api/limits/usage", nil, map[string]string{"X-Control-Token": "wrong"}); code != http.StatusUnauthorized {
		t.Fatalf("no token: %d", code)
	}
	if err := e.lim.Allow("agent-1", "905550000010@s.whatsapp.net"); err != nil {
		t.Fatal(err)
	}
	var u limits.Usage
	e.ok("GET", "/api/limits/usage", nil, &u)
	if u.AccountDay != (limits.Window{Used: 1, Limit: 200}) ||
		u.ChatHour != (limits.Window{Used: 1, Limit: 20, Key: "905550000010@s.whatsapp.net"}) ||
		u.AgentMinute != (limits.Window{Used: 1, Limit: 6, Key: "agent-1"}) ||
		u.AgentHour != (limits.Window{Used: 1, Limit: 60, Key: "agent-1"}) || u.Kill {
		t.Fatalf("usage %+v", u)
	}
	if code, _ := e.req("POST", "/api/limits/usage", nil, nil); code/100 == 2 {
		t.Fatalf("POST accepted: %d", code)
	}
}

// hookGate wraps the real gate and runs a hook before reloading it (a message arriving
// while the old index still allows the chat).
type hookGate struct {
	*gate.Gate
	before func()
}

func (f *hookGate) Reload(ctx context.Context) error {
	if f.before != nil {
		f.before()
	}
	return f.Gate.Reload(ctx)
}

func (e *apiEnv) withGate(g GateAPI) {
	e.api = New(Deps{
		Store: e.db, WA: e.wa, Gate: g, Hub: e.hub, Limiter: e.lim, Connect: e.broker,
		Token: testToken, Version: "test", Log: zerolog.Nop(), Heartbeat: 50 * time.Millisecond, MonitorPoll: 20 * time.Millisecond,
	})
	e.t.Cleanup(e.api.Close)
	e.srv = httptest.NewServer(e.api)
	e.t.Cleanup(e.srv.Close)
}

func TestAPI_GateReloadFailureFailsClosed(t *testing.T) {
	ctx := context.Background()
	idxErr := errors.New("db busy")
	e := newAPIEnv(t)
	broken := false
	g := gate.New(func(ctx context.Context) (map[string][]string, error) {
		if broken {
			return nil, idxErr
		}
		return e.db.MembershipIndex(ctx)
	}, gate.StoreResolver(e.db.PNForLID))
	if err := g.Reload(ctx); err != nil {
		t.Fatal(err)
	}
	e.withGate(g)
	chat := types.NewJID("905321111112", types.DefaultUserServer)
	e.wa.numbers["+905321111112"] = chat
	var p struct{ ID string }
	e.ok("POST", "/api/projects", map[string]any{"name": "Alpha", "color": "#f00"}, &p)
	e.ok("POST", "/api/projects/"+p.ID+"/members", map[string]any{"kind": "contact", "phone": "+905321111112"}, nil)
	if got := g.Projects(ctx, chat); len(got) != 1 {
		t.Fatalf("gate after add: %v", got)
	}
	broken = true
	if code, _ := e.req("POST", "/api/projects/"+p.ID+"/archive", nil, nil); code != http.StatusInternalServerError {
		t.Fatalf("archive with failing reload: %d", code)
	}
	if got := g.Projects(ctx, chat); len(got) != 0 {
		t.Fatalf("gate still allows after failed reload: %v", got)
	}
}

func TestAPI_RemoveMemberPurgesMessagesSavedBeforeReload(t *testing.T) {
	ctx := context.Background()
	e := newAPIEnv(t)
	fg := &hookGate{Gate: e.g}
	e.withGate(fg)
	chat := types.NewJID("905321111113", types.DefaultUserServer)
	e.wa.numbers["+905321111113"] = chat
	var p struct{ ID string }
	e.ok("POST", "/api/projects", map[string]any{"name": "Alpha", "color": "#f00"}, &p)
	e.ok("POST", "/api/projects/"+p.ID+"/members", map[string]any{"kind": "contact", "phone": "+905321111113"}, nil)
	fg.before = func() { // arrives after RemoveMember purged, before the gate reloads
		if err := e.db.SaveMessage(ctx, model.Event{ID: "late", Chat: chat.String(), Sender: chat.String(),
			TS: time.Now(), Type: "text", Text: "x"}); err != nil {
			t.Error(err)
		}
	}
	e.ok("DELETE", "/api/projects/"+p.ID+"/members/"+chat.String(), nil, nil)
	if h, _ := e.db.History(ctx, chat.String(), time.Time{}, 10); len(h) != 0 {
		t.Fatalf("message saved in the gap kept: %+v", h)
	}
}

func TestReservedAgentNames(t *testing.T) {
	for _, n := range []string{"kullanıcı", "KULLANICI", "anonymous", "Pigeonhole", "system", "You", "siz",
		"Unknown  client", "Bilinmeyen istemci", "extension:x"} {
		if !reservedName(n) {
			t.Errorf("%q not reserved", n)
		}
	}
	for _, n := range []string{"claude", "Claude Desktop", "system tool", "you2"} {
		if reservedName(n) {
			t.Errorf("%q reserved", n)
		}
	}
	e := newAPIEnv(t)
	var p struct{ ID string }
	e.ok("POST", "/api/projects", map[string]any{"name": "A"}, &p)
	if code, _ := e.req("POST", "/api/agents", map[string]any{"name": "kullanıcı", "project_ids": []string{p.ID}}, nil); code != http.StatusBadRequest {
		t.Fatalf("reserved name accepted: %d", code)
	}
}

func TestAPI_KillBlocksReadingSetting(t *testing.T) {
	e := newAPIEnv(t)
	var s map[string]any
	e.ok("GET", "/api/settings", nil, &s)
	if s[KillBlocksReadingKey] != false {
		t.Fatalf("default %v", s[KillBlocksReadingKey])
	}
	if code, _ := e.req("PUT", "/api/settings", map[string]any{KillBlocksReadingKey: "yes"}, nil); code != http.StatusBadRequest {
		t.Fatalf("non-bool accepted: %d", code)
	}
	e.ok("PUT", "/api/settings", map[string]any{KillBlocksReadingKey: true}, &s)
	if s[KillBlocksReadingKey] != true {
		t.Fatalf("after put %v", s)
	}
	if e.lim.ReadsBlocked() {
		t.Fatal("reads blocked with the kill switch off")
	}
	e.ok("POST", "/api/kill", map[string]any{"on": true}, nil)
	if !e.lim.ReadsBlocked() {
		t.Fatal("reads not blocked: kill on + setting on")
	}
	if a := e.lastAudit("settings.update"); !strings.Contains(a.Detail, KillBlocksReadingKey+"=1") {
		t.Fatalf("audit %+v", a)
	}
	e.ok("PUT", "/api/settings", map[string]any{KillBlocksReadingKey: false}, nil)
	if e.lim.ReadsBlocked() {
		t.Fatal("reads still blocked after turning the setting off")
	}
}

func TestAPI_SystemNotificationsSetting(t *testing.T) {
	e := newAPIEnv(t)
	var s map[string]any
	e.ok("GET", "/api/settings", nil, &s)
	if s[SystemNotificationsKey] != false {
		t.Fatalf("default %v (notifications are opt-in)", s[SystemNotificationsKey])
	}
	if code, _ := e.req("PUT", "/api/settings", map[string]any{SystemNotificationsKey: 1}, nil); code != http.StatusBadRequest {
		t.Fatalf("non-bool accepted: %d", code)
	}
	e.ok("PUT", "/api/settings", map[string]any{SystemNotificationsKey: true}, &s)
	if s[SystemNotificationsKey] != true {
		t.Fatalf("after put %v", s)
	}
	e.ok("GET", "/api/settings", nil, &s)
	if s[SystemNotificationsKey] != true {
		t.Fatalf("not persisted %v", s)
	}
}

func TestShutdown(t *testing.T) {
	e := newAPIEnv(t)
	if code, _ := e.req("POST", "/api/shutdown", nil, nil); code != http.StatusNotFound {
		t.Fatalf("without Shutdown: %d", code)
	}
	called := make(chan struct{})
	e.api.d.Shutdown = func() { close(called) }
	if code, _ := e.req("POST", "/api/shutdown", nil, map[string]string{"X-Control-Token": "wrong"}); code != http.StatusUnauthorized {
		t.Fatalf("bad token: %d", code)
	}
	if code, _ := e.req("POST", "/api/shutdown", nil, nil); code != http.StatusAccepted {
		t.Fatalf("shutdown: %d", code)
	}
	select {
	case <-called:
	case <-time.After(5 * time.Second):
		t.Fatal("Shutdown not called")
	}
}

// silentConnect is a Connect whose changes are never published, as if every bus message
// about them were dropped.
type silentConnect struct {
	mu      sync.Mutex
	pending []oauth.View
}

func (c *silentConnect) Pending() []oauth.View {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]oauth.View{}, c.pending...)
}
func (c *silentConnect) set(v ...oauth.View) {
	c.mu.Lock()
	c.pending = v
	c.mu.Unlock()
}
func (c *silentConnect) Approve(context.Context, string, string, bool, []string) (store.Agent, error) {
	return store.Agent{}, errors.New("not supported")
}
func (c *silentConnect) Deny(string) error           { return nil }
func (c *silentConnect) ClientName(string) string    { return "" }
func (c *silentConnect) OnChange(func([]oauth.View)) {}

// A missed connect_requests message must not leave the tray with a stale list: the events
// stream re-sends the list (and the state) when the poll sees it changed.
func TestAPI_EventsResyncMissedConnectRequests(t *testing.T) {
	e := newAPIEnv(t)
	sc := &silentConnect{}
	sc.set(oauth.View{ID: "r1", ClientName: "Claude Code"})
	e.api.d.Connect = sc
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	r, _ := http.NewRequestWithContext(ctx, "GET", e.srv.URL+"/api/events", nil)
	r.Header.Set("X-Control-Token", testToken)
	resp, err := http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	lines := make(chan string, 100)
	go func() {
		s := bufio.NewScanner(resp.Body)
		for s.Scan() {
			lines <- s.Text()
		}
		close(lines)
	}()
	waitFor(t, lines, "event: connect_requests")
	if d := waitFor(t, lines, "data: "); !strings.Contains(d, `"r1"`) {
		t.Fatalf("initial list %q", d)
	}
	sc.set() // answered, but nobody was told
	waitFor(t, lines, "event: connect_requests")
	if d := waitFor(t, lines, "data: "); d != `data: {"requests":[]}` {
		t.Fatalf("resynced list %q", d)
	}
}
