package mcpserver

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rs/zerolog"
	"go.mau.fi/whatsmeow/types"

	"github.com/furkanmeclis/pigeonhole/sidecar/internal/alerts"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/gate"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/limits"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/model"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/monitor"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/privacy"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/quiet"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/store"
)

const (
	chatA1  = "905321111111@s.whatsapp.net" // P1 contact
	groupA1 = "120363000000000001@g.us"     // P1 group
	chatB1  = "905322222222@s.whatsapp.net" // P2 contact
	chatC1  = "905323333333@s.whatsapp.net" // P3 (archived) contact
	chatX   = "905329999999@s.whatsapp.net" // in no project
)

// pngBytes is a minimal valid PNG header (enough for content sniffing).
var pngBytes = append([]byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR"), bytes.Repeat([]byte{0}, 32)...)

type sentCall struct {
	Op      string
	Chat    string
	Text    string
	ReplyTo string
	Target  string
	Emoji   string
	Kind    string
	Mime    string
	Size    int
	Caption string
	On      bool
}

type fakeSender struct {
	mu      sync.Mutex
	calls   []sentCall
	panicky bool
}

func (f *fakeSender) add(c sentCall) {
	f.mu.Lock()
	f.calls = append(f.calls, c)
	f.mu.Unlock()
}

func (f *fakeSender) sends() []sentCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []sentCall
	for _, c := range f.calls {
		if c.Op != "typing" {
			out = append(out, c)
		}
	}
	return out
}

func (f *fakeSender) count() int { return len(f.all()) }

func (f *fakeSender) all() []sentCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]sentCall(nil), f.calls...)
}

func (f *fakeMedia) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

func rid(e *model.Event) string {
	if e == nil {
		return ""
	}
	return e.ID
}

func (f *fakeSender) SendText(_ context.Context, chat types.JID, text string, replyTo *model.Event) (string, error) {
	f.mu.Lock()
	p := f.panicky
	f.mu.Unlock()
	if p {
		panic("boom")
	}
	f.add(sentCall{Op: "text", Chat: chat.String(), Text: text, ReplyTo: rid(replyTo)})
	return "SENT1", nil
}
func (f *fakeSender) SendReaction(_ context.Context, target model.Event, emoji string) error {
	f.add(sentCall{Op: "reaction", Chat: target.Chat, Target: target.ID, Emoji: emoji})
	return nil
}
func (f *fakeSender) SendMedia(_ context.Context, chat types.JID, data []byte, kind, mime, caption string, replyTo *model.Event) (string, error) {
	f.add(sentCall{Op: "media", Chat: chat.String(), Kind: kind, Mime: mime, Size: len(data), Caption: caption, ReplyTo: rid(replyTo)})
	return "SENT2", nil
}
func (f *fakeSender) MarkRead(_ context.Context, ev model.Event) error {
	f.add(sentCall{Op: "read", Chat: ev.Chat, Target: ev.ID})
	return nil
}
func (f *fakeSender) Typing(_ context.Context, chat types.JID, on bool) error {
	f.add(sentCall{Op: "typing", Chat: chat.String(), On: on})
	return nil
}

type fakeMedia struct {
	mu    sync.Mutex
	calls int
	data  []byte
	db    *store.DB // like wa.Client, records the path via SetMediaPath
}

func (f *fakeMedia) DownloadMedia(ctx context.Context, ev model.Event, mediaDir string) (string, error) {
	f.mu.Lock()
	f.calls++
	f.mu.Unlock()
	dir := filepath.Join(mediaDir, ev.Chat)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	p := filepath.Join(dir, ev.ID+".png")
	if err := os.WriteFile(p, f.data, 0o600); err != nil {
		return "", err
	}
	return p, f.db.SetMediaPath(ctx, ev.Chat, ev.ID, p)
}

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

type env struct {
	t        *testing.T
	db       *store.DB
	gate     *gate.Gate
	hub      *monitor.Hub
	lim      *limits.Limiter
	snd      *fakeSender
	md       *fakeMedia
	srv      *httptest.Server
	outbox   string
	mediaDir string
	p1, p2   store.Project
	p3       store.Project
	tokA     string // rw, P1 + P3(archived)
	tokB     string // rw, P2
	tokRO    string // read-only, P1
	agentA   store.Agent
	agentB   store.Agent

	hookMu    sync.Mutex
	sleepHook func()
	srvInt    *Server
	// afterSends counts Deps.AfterSend calls.
	afterSends atomic.Int32
	tx         *fakeTx
	hf         *fakeFiller
	kw         *alerts.Alerter
	// quiet is the quiet hours configuration (nil = default, off); fixedNow, if set, is the
	// server's clock.
	quiet    atomic.Pointer[quiet.Config]
	fixedNow atomic.Pointer[time.Time]
	queued   atomic.Int32 // Deps.OnQueue calls
}

func (e *env) now() time.Time {
	if t := e.fixedNow.Load(); t != nil {
		return *t
	}
	return time.Now()
}

func (e *env) setNow(t time.Time) { e.fixedNow.Store(&t) }

func (e *env) setSleepHook(f func()) {
	e.hookMu.Lock()
	e.sleepHook = f
	e.hookMu.Unlock()
}

func newEnv(t *testing.T) *env {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	db, err := store.Open(ctx, filepath.Join(dir, "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	e := &env{t: t, db: db, snd: &fakeSender{}, md: &fakeMedia{data: pngBytes, db: db}, tx: &fakeTx{},
		outbox: filepath.Join(dir, "outbox"), mediaDir: filepath.Join(dir, "media")}
	for _, d := range []string{e.outbox, e.mediaDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	e.p1, err = db.CreateProject(ctx, "Alpha", "#f00")
	must(err)
	e.p2, err = db.CreateProject(ctx, "Beta", "#0f0")
	must(err)
	e.p3, err = db.CreateProject(ctx, "Gamma", "#00f")
	must(err)
	must(db.AddMember(ctx, e.p1.ID, store.Member{Kind: "contact", JID: chatA1, DisplayName: "Ali"}))
	must(db.AddMember(ctx, e.p1.ID, store.Member{Kind: "group", JID: groupA1, DisplayName: "Team"}))
	must(db.AddMember(ctx, e.p2.ID, store.Member{Kind: "contact", JID: chatB1, DisplayName: "Bob"}))
	must(db.AddMember(ctx, e.p3.ID, store.Member{Kind: "contact", JID: chatC1, DisplayName: "Cem"}))
	must(db.ArchiveProject(ctx, e.p3.ID))

	e.agentA, e.tokA, err = db.CreateAgent(ctx, "agent-a", true, []string{e.p1.ID, e.p3.ID})
	must(err)
	e.agentB, e.tokB, err = db.CreateAgent(ctx, "agent-b", true, []string{e.p2.ID})
	must(err)
	_, e.tokRO, err = db.CreateAgent(ctx, "agent-ro", false, []string{e.p1.ID})
	must(err)

	e.gate = gate.New(db.MembershipIndex, gate.StoreResolver(db.PNForLID))
	must(e.gate.Reload(ctx))
	e.hub = monitor.New(nil)
	e.hf = &fakeFiller{}
	e.kw = alerts.NewAlerter(e.hub, db, nil)
	ck := &clock{t: time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)}
	e.lim = limits.New(limits.DefaultConfig(), ck.Now)

	h := New(Deps{
		Store:     db,
		Gate:      e.gate,
		Hub:       e.hub,
		Limiter:   e.lim,
		Sender:    e.snd,
		Media:     e.md,
		MediaDir:  e.mediaDir,
		OutboxDir: e.outbox,
		Log:       zerolog.Nop(),
		Sleep: func(context.Context, time.Duration) error {
			e.hookMu.Lock()
			f := e.sleepHook
			e.hookMu.Unlock()
			if f != nil {
				f()
			}
			return nil
		},
		RevokePoll:  20 * time.Millisecond,
		AfterSend:   func() { e.afterSends.Add(1) },
		Transcriber: e.tx,
		Redact:      func(ctx context.Context) privacy.Config { return privacy.Load(ctx, db) },
		Keywords:    e.kw,
		History:     e.hf,
		Clock:       e.now,
		Quiet: func(context.Context) quiet.Config {
			if c := e.quiet.Load(); c != nil {
				return *c
			}
			return quiet.Default()
		},
		OnQueue: func() { e.queued.Add(1) },
	})
	e.srv = httptest.NewServer(h)
	e.srvInt = h.(*authHandler).s
	t.Cleanup(e.srv.Close)
	return e
}

type authRT struct {
	tok string
	rt  http.RoundTripper
}

func (a authRT) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	if a.tok != "" {
		r.Header.Set("Authorization", "Bearer "+a.tok)
	}
	return a.rt.RoundTrip(r)
}

func (e *env) connect(tok string) (*mcp.ClientSession, error) {
	c := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	tr := &mcp.StreamableClientTransport{
		Endpoint:             e.srv.URL,
		HTTPClient:           &http.Client{Transport: authRT{tok: tok, rt: http.DefaultTransport}},
		DisableStandaloneSSE: true,
		MaxRetries:           -1,
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return c.Connect(ctx, tr, nil)
}

func (e *env) session(tok string, hello bool) *mcp.ClientSession {
	e.t.Helper()
	cs, err := e.connect(tok)
	if err != nil {
		e.t.Fatalf("connect: %v", err)
	}
	e.t.Cleanup(func() { cs.Close() })
	if hello {
		r := e.call(cs, "hello", map[string]any{"client": "test-client", "purpose": "unit tests"})
		if r.IsError {
			e.t.Fatalf("hello failed: %s", text(r))
		}
	}
	return cs
}

func (e *env) callErr(cs *mcp.ClientSession, name string, args map[string]any) (*mcp.CallToolResult, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 70*time.Second)
	defer cancel()
	if args == nil {
		args = map[string]any{}
	}
	return cs.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
}

func (e *env) call(cs *mcp.ClientSession, name string, args map[string]any) *mcp.CallToolResult {
	e.t.Helper()
	r, err := e.callErr(cs, name, args)
	if err != nil {
		e.t.Fatalf("%s: %v", name, err)
	}
	return r
}

func text(r *mcp.CallToolResult) string {
	var b strings.Builder
	for _, c := range r.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			b.WriteString(tc.Text)
		}
	}
	return b.String()
}

func decode(t *testing.T, r *mcp.CallToolResult, v any) {
	t.Helper()
	if r.IsError {
		t.Fatalf("unexpected tool error: %s", text(r))
	}
	b, err := json.Marshal(r.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, v); err != nil {
		t.Fatalf("decode %s: %v", b, err)
	}
}

func wantErr(t *testing.T, r *mcp.CallToolResult, sub string) {
	t.Helper()
	if !r.IsError {
		t.Fatalf("want tool error containing %q, got success: %s", sub, text(r))
	}
	if !strings.Contains(text(r), sub) {
		t.Fatalf("want error containing %q, got %q", sub, text(r))
	}
}

func (e *env) audit(actor string) []store.Entry {
	e.t.Helper()
	es, err := e.db.ListAudit(context.Background(), store.AuditFilter{Limit: 1000, Actor: actor})
	if err != nil {
		e.t.Fatal(err)
	}
	return es
}

func (e *env) lastAudit(actor, action string) store.Entry {
	e.t.Helper()
	for _, a := range e.audit(actor) {
		if a.Action == action {
			return a
		}
	}
	e.t.Fatalf("no audit entry actor=%s action=%s", actor, action)
	return store.Entry{}
}

func (e *env) saveMsg(id, chat, txt string, media *model.Media) {
	e.t.Helper()
	ev := model.Event{ID: id, Chat: chat, Sender: chat, TS: time.Now(), Type: "text", Text: txt, Media: media}
	if media != nil {
		ev.Type = media.Kind
	}
	if err := e.db.SaveMessage(context.Background(), ev); err != nil {
		e.t.Fatal(err)
	}
}

func postRaw(t *testing.T, url, tok, sid string, body string) *http.Response {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPost, url, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	if sid != "" {
		req.Header.Set("Mcp-Session-Id", sid)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

const initBody = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"x","version":"1"}}}`

// ---------------------------------------------------------------------------

func TestMCP_NoTokenUnauthorized(t *testing.T) {
	e := newEnv(t)
	for _, tok := range []string{"", "wag_bogus"} {
		resp := postRaw(t, e.srv.URL, tok, "", initBody)
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("tok=%q: status %d", tok, resp.StatusCode)
		}
		// RFC 9728: the challenge points at the protected resource metadata.
		wa := resp.Header.Get("WWW-Authenticate")
		want := `resource_metadata="` + e.srv.URL + `/.well-known/oauth-protected-resource/mcp"`
		if !strings.HasPrefix(wa, "Bearer ") || !strings.Contains(wa, want) {
			t.Fatalf("tok=%q: WWW-Authenticate %q", tok, wa)
		}
		if tok != "" && !strings.Contains(wa, `error="invalid_token"`) {
			t.Fatalf("invalid token challenge %q", wa)
		}
		var body map[string]string
		if err := json.Unmarshal(b, &body); err != nil || body["error"] != "unauthorized" {
			t.Fatalf("body %q", b)
		}
	}
	if _, err := e.connect(""); err == nil {
		t.Fatal("client connect without token must fail")
	}
	es := e.audit("anonymous")
	if len(es) < 1 {
		t.Fatalf("want anonymous denied audit rows, got %d", len(es))
	}
	for _, a := range es {
		if a.Result != "denied" || strings.Contains(a.Detail, "wag_bogus") {
			t.Fatalf("bad audit %+v", a)
		}
	}
	// Revoked token -> 401 too, audited under the agent name.
	if err := e.db.RevokeAgent(context.Background(), e.agentB.ID); err != nil {
		t.Fatal(err)
	}
	resp := postRaw(t, e.srv.URL, e.tokB, "", initBody)
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("revoked: status %d", resp.StatusCode)
	}
	if a := e.audit("agent-b"); len(a) == 0 || a[0].Result != "denied" {
		t.Fatalf("revoked audit: %+v", a)
	}
}

func TestMCP_HelloRequired(t *testing.T) {
	e := newEnv(t)
	cs := e.session(e.tokA, false)
	for _, tool := range []string{"list_projects", "open_monitor", "send_message", "get_history", "mark_read"} {
		args := map[string]any{"project_id": e.p1.ID, "chat": chatA1, "text": "x", "message_id": "M"}
		r := e.call(cs, tool, args)
		wantErr(t, r, "call hello first")
	}
	if a := e.lastAudit("agent-a", "list_projects"); a.Result != "denied" {
		t.Fatalf("audit %+v", a)
	}
	wantErr(t, e.call(cs, "hello", map[string]any{"client": "  ", "purpose": "p"}), "client")
	wantErr(t, e.call(cs, "hello", map[string]any{"client": "c", "purpose": strings.Repeat("x", 301)}), "purpose")
	r := e.call(cs, "hello", map[string]any{"client": "claude-code", "purpose": "triage support chats"})
	var out struct {
		Agent    string `json:"agent"`
		CanWrite bool   `json:"can_write"`
		Projects []struct {
			ID, Name string
		} `json:"projects"`
		Limits map[string]int `json:"limits"`
	}
	decode(t, r, &out)
	if out.Agent != "agent-a" || !out.CanWrite || len(out.Projects) != 1 || out.Projects[0].ID != e.p1.ID || out.Limits["agent_per_minute"] != 6 {
		t.Fatalf("hello out %+v", out)
	}
	if a := e.lastAudit("agent-a", "hello"); a.Result != "ok" || a.Detail != "client=claude-code; purpose=triage support chats" {
		t.Fatalf("hello audit %+v", a)
	}
	if r := e.call(cs, "list_projects", nil); r.IsError {
		t.Fatalf("after hello: %s", text(r))
	}
	// hello is per session: a second session must say hello again.
	cs2 := e.session(e.tokA, false)
	wantErr(t, e.call(cs2, "list_projects", nil), "call hello first")
}

func TestMCP_ListProjectsOnlyGranted(t *testing.T) {
	e := newEnv(t)
	cs := e.session(e.tokA, true)
	var out struct {
		Projects []struct {
			ID      string `json:"id"`
			Name    string `json:"name"`
			Members []struct {
				JID         string `json:"chat"`
				Kind        string `json:"kind"`
				DisplayName string `json:"display_name"`
			} `json:"members"`
		} `json:"projects"`
	}
	decode(t, e.call(cs, "list_projects", nil), &out)
	if len(out.Projects) != 1 || out.Projects[0].ID != e.p1.ID || out.Projects[0].Name != "Alpha" {
		t.Fatalf("projects %+v", out)
	}
	if len(out.Projects[0].Members) != 2 {
		t.Fatalf("members %+v", out.Projects[0].Members)
	}
	got := map[string]string{}
	for _, m := range out.Projects[0].Members {
		got[m.JID] = m.Kind + "/" + m.DisplayName
	}
	if got[chatA1] != "contact/Ali" || got[groupA1] != "group/Team" {
		t.Fatalf("members %v", got)
	}
	if strings.Contains(text(e.call(cs, "list_projects", nil)), chatB1) {
		t.Fatal("leaked other project member")
	}
}

func TestMCP_MonitorFlow(t *testing.T) {
	e := newEnv(t)
	cs := e.session(e.tokA, true)
	wantErr(t, e.call(cs, "open_monitor", map[string]any{"project_id": e.p2.ID}), "not permitted")
	var om struct {
		MonitorID string `json:"monitor_id"`
	}
	decode(t, e.call(cs, "open_monitor", map[string]any{"project_id": e.p1.ID}), &om)
	if om.MonitorID == "" {
		t.Fatal("no monitor id")
	}
	done := make(chan *mcp.CallToolResult, 1)
	go func() {
		r, _ := e.callErr(cs, "wait_for_messages", map[string]any{"monitor_id": om.MonitorID, "timeout_s": 10})
		done <- r
	}()
	time.Sleep(150 * time.Millisecond)
	e.hub.Publish(model.Event{ID: "E1", Chat: chatA1, Sender: chatA1, Type: "text", Text: "hi", TS: time.Now()}, []string{e.p1.ID})
	var r *mcp.CallToolResult
	select {
	case r = <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("wait did not return")
	}
	var wo struct {
		Events []struct {
			ID   string `json:"id"`
			Chat string `json:"chat"`
			Text string `json:"text"`
		} `json:"events"`
		Dropped int `json:"dropped"`
	}
	decode(t, r, &wo)
	if len(wo.Events) != 1 || wo.Events[0].ID != "E1" || wo.Events[0].Text != "hi" {
		t.Fatalf("events %+v", wo)
	}
	// Timeout path returns an empty batch.
	start := time.Now()
	decode(t, e.call(cs, "wait_for_messages", map[string]any{"monitor_id": om.MonitorID, "timeout_s": 1}), &wo)
	if len(wo.Events) != 0 || time.Since(start) < 900*time.Millisecond {
		t.Fatalf("timeout batch %+v after %v", wo, time.Since(start))
	}
	if r := e.call(cs, "close_monitor", map[string]any{"monitor_id": om.MonitorID}); r.IsError {
		t.Fatalf("close: %s", text(r))
	}
	wantErr(t, e.call(cs, "wait_for_messages", map[string]any{"monitor_id": om.MonitorID, "timeout_s": 1}), "monitor not found")
	if a := e.lastAudit("agent-a", "open_monitor"); a.Result != "ok" || a.Target != e.p1.ID {
		t.Fatalf("audit %+v", a)
	}
}

func TestMCP_SendDeniedUnlisted(t *testing.T) {
	e := newEnv(t)
	cs := e.session(e.tokA, true)
	for _, chat := range []string{chatX, chatB1, "+905329999999", "905322222222"} {
		wantErr(t, e.call(cs, "send_message", map[string]any{"chat": chat, "text": "hello"}), "not permitted")
	}
	if n := len(e.snd.sends()); n != 0 {
		t.Fatalf("sender called %d times", n)
	}
	if e.snd.count() != 0 {
		t.Fatal("typing must not be sent for denied chats")
	}
	if a := e.lastAudit("agent-a", "send_message"); a.Result != "denied" {
		t.Fatalf("audit %+v", a)
	}
	// Allowed chat works, accepts "+number" form.
	r := e.call(cs, "send_message", map[string]any{"chat": "+905321111111", "text": "hello"})
	if r.IsError {
		t.Fatalf("send: %s", text(r))
	}
	s := e.snd.sends()
	if len(s) != 1 || s[0].Chat != chatA1 || s[0].Text != "hello" {
		t.Fatalf("sends %+v", s)
	}
}

func TestMCP_SendReadOnlyAgentDenied(t *testing.T) {
	e := newEnv(t)
	e.saveMsg("M1", chatA1, "hi", nil)
	cs := e.session(e.tokRO, true)
	wantErr(t, e.call(cs, "send_message", map[string]any{"chat": chatA1, "text": "x"}), "read-only agent")
	wantErr(t, e.call(cs, "send_reaction", map[string]any{"message_id": "M1", "emoji": "👍"}), "read-only agent")
	wantErr(t, e.call(cs, "mark_read", map[string]any{"message_id": "M1"}), "read-only agent")
	wantErr(t, e.call(cs, "send_media", map[string]any{"chat": chatA1, "data_base64": base64.StdEncoding.EncodeToString(pngBytes)}), "read-only agent")
	if e.snd.count() != 0 {
		t.Fatalf("sender called: %+v", e.snd.all())
	}
	if a := e.lastAudit("agent-ro", "send_message"); a.Result != "denied" {
		t.Fatalf("audit %+v", a)
	}
}

func TestMCP_SendRateLimited(t *testing.T) {
	e := newEnv(t)
	cs := e.session(e.tokA, true)
	for i := 0; i < 6; i++ {
		if r := e.call(cs, "send_message", map[string]any{"chat": chatA1, "text": "x"}); r.IsError {
			t.Fatalf("send %d: %s", i, text(r))
		}
	}
	wantErr(t, e.call(cs, "send_message", map[string]any{"chat": chatA1, "text": "x"}), "rate limited (agent_minute), retry after 60s")
	if n := len(e.snd.sends()); n != 6 {
		t.Fatalf("sends %d", n)
	}
	if a := e.lastAudit("agent-a", "send_message"); a.Result != "denied" || !strings.Contains(a.Detail, "rate limited") {
		t.Fatalf("audit %+v", a)
	}
}

func TestMCP_ReactionToForeignMessageNotFound(t *testing.T) {
	e := newEnv(t)
	e.saveMsg("MB", chatB1, "bob's message", nil)
	e.saveMsg("MX", chatX, "outsider", nil)
	cs := e.session(e.tokA, true)
	missing := text(e.call(cs, "send_reaction", map[string]any{"message_id": "NOPE", "emoji": "👍"}))
	for _, id := range []string{"MB", "MX"} {
		r := e.call(cs, "send_reaction", map[string]any{"message_id": id, "emoji": "👍"})
		wantErr(t, r, "message not found")
		if text(r) != missing {
			t.Fatalf("existence leak: %q vs %q", text(r), missing)
		}
		wantErr(t, e.call(cs, "mark_read", map[string]any{"message_id": id}), "message not found")
		wantErr(t, e.call(cs, "get_media", map[string]any{"message_id": id}), "message not found")
	}
	if e.snd.count() != 0 {
		t.Fatalf("sender called: %+v", e.snd.all())
	}
	for _, a := range e.audit("agent-a") {
		if strings.Contains(a.Target+a.Detail, chatB1) || strings.Contains(a.Target+a.Detail, chatX) {
			t.Fatalf("audit leaks foreign chat: %+v", a)
		}
	}
	// Own message works.
	e.saveMsg("MA", chatA1, "mine", nil)
	if r := e.call(cs, "send_reaction", map[string]any{"message_id": "MA", "emoji": "👍"}); r.IsError {
		t.Fatalf("react: %s", text(r))
	}
}

func TestMCP_RevokeEndsWait(t *testing.T) {
	e := newEnv(t)
	cs := e.session(e.tokA, true)
	var om struct {
		MonitorID string `json:"monitor_id"`
	}
	decode(t, e.call(cs, "open_monitor", map[string]any{"project_id": e.p1.ID}), &om)
	type res struct {
		r   *mcp.CallToolResult
		err error
	}
	done := make(chan res, 1)
	go func() {
		r, err := e.callErr(cs, "wait_for_messages", map[string]any{"monitor_id": om.MonitorID, "timeout_s": 55})
		done <- res{r, err}
	}()
	time.Sleep(150 * time.Millisecond)
	if err := e.db.RevokeAgent(context.Background(), e.agentA.ID); err != nil {
		t.Fatal(err)
	}
	select {
	case x := <-done:
		if x.err == nil && !x.r.IsError {
			t.Fatalf("wait after revoke succeeded: %s", text(x.r))
		}
	case <-time.After(5 * time.Second):
		t.Fatal("revoke did not end the wait")
	}
	if _, err := e.callErr(cs, "list_projects", nil); err == nil {
		t.Fatal("revoked agent call must fail")
	}
	if len(e.hub.Active()) != 0 {
		t.Fatalf("monitors still open: %+v", e.hub.Active())
	}
}

func TestMCP_EveryCallAudited(t *testing.T) {
	e := newEnv(t)
	cs := e.session(e.tokA, false)
	before := len(e.audit("agent-a"))
	calls := []struct {
		name string
		args map[string]any
	}{
		{"list_projects", nil}, // denied: no hello
		{"hello", map[string]any{"client": "c", "purpose": "p"}},
		{"list_projects", nil},
		{"open_monitor", map[string]any{"project_id": e.p2.ID}}, // denied
		{"open_monitor", map[string]any{"project_id": e.p1.ID}}, // ok
		{"get_history", map[string]any{"project_id": e.p1.ID, "chat": chatA1}},
		{"send_message", map[string]any{"chat": chatX, "text": "x"}},  // denied
		{"send_message", map[string]any{"chat": chatA1, "text": "x"}}, // ok
		{"send_message", map[string]any{"chat": chatA1}},              // invalid args (missing text)
		{"get_media", map[string]any{"message_id": "nope"}},
		{"close_monitor", map[string]any{"monitor_id": "mon_x"}},
	}
	for _, c := range calls {
		e.call(cs, c.name, c.args)
	}
	var es []store.Entry
	for _, a := range e.audit("agent-a") {
		if a.Action != "send_attempt" {
			es = append(es, a)
		}
	}
	if got := len(es) - before; got != len(calls) {
		for _, a := range es {
			t.Logf("%s %s %s %s", a.Action, a.Target, a.Result, a.Detail)
		}
		t.Fatalf("audited %d calls, want %d", got, len(calls))
	}
	for _, a := range es {
		if a.Result != "ok" && a.Result != "denied" && a.Result != "error" {
			t.Fatalf("bad result %+v", a)
		}
	}
}

func TestMCP_SessionHijackOtherAgent401(t *testing.T) {
	e := newEnv(t)
	cs := e.session(e.tokA, true)
	sid := cs.ID()
	if sid == "" {
		t.Fatal("no session id")
	}
	body := `{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"list_projects","arguments":{}}}`
	resp := postRaw(t, e.srv.URL, e.tokB, sid, body)
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status %d body %s", resp.StatusCode, b)
	}
	if strings.Contains(string(b), "Alpha") {
		t.Fatal("leaked data")
	}
	if a := e.audit("agent-b"); len(a) == 0 || a[0].Result != "denied" {
		t.Fatalf("audit %+v", a)
	}
	// Owner still works.
	if r := e.call(cs, "list_projects", nil); r.IsError {
		t.Fatalf("owner: %s", text(r))
	}
}

func TestMCP_ArchivedProjectInvisible(t *testing.T) {
	e := newEnv(t)
	e.saveMsg("MC", chatC1, "archived chat msg", nil)
	cs := e.session(e.tokA, true)
	if strings.Contains(text(e.call(cs, "list_projects", nil)), e.p3.ID) {
		t.Fatal("archived project listed")
	}
	wantErr(t, e.call(cs, "open_monitor", map[string]any{"project_id": e.p3.ID}), "not permitted")
	wantErr(t, e.call(cs, "get_history", map[string]any{"project_id": e.p3.ID, "chat": chatC1}), "not permitted")
	wantErr(t, e.call(cs, "send_message", map[string]any{"chat": chatC1, "text": "x"}), "not permitted")
	wantErr(t, e.call(cs, "send_reaction", map[string]any{"message_id": "MC", "emoji": "👍"}), "message not found")
}

func TestMCP_HistoryOtherProjectChatDenied(t *testing.T) {
	e := newEnv(t)
	e.saveMsg("H1", chatA1, "one", nil)
	e.saveMsg("H2", chatA1, "two", nil)
	e.saveMsg("HB", chatB1, "bob", nil)
	cs := e.session(e.tokA, true)
	wantErr(t, e.call(cs, "get_history", map[string]any{"project_id": e.p1.ID, "chat": chatB1}), "not permitted")
	wantErr(t, e.call(cs, "get_history", map[string]any{"project_id": e.p2.ID, "chat": chatB1}), "not permitted")
	var out struct {
		Events []struct {
			ID, Text string
		} `json:"events"`
	}
	decode(t, e.call(cs, "get_history", map[string]any{"project_id": e.p1.ID, "chat": "905321111111", "limit": 10}), &out)
	if len(out.Events) != 2 {
		t.Fatalf("history %+v", out)
	}
	wantErr(t, e.call(cs, "get_history", map[string]any{"project_id": e.p1.ID, "chat": chatA1, "before": "yesterday"}), "before")
}

func TestMCP_SendMediaPathOutsideOutboxDenied(t *testing.T) {
	e := newEnv(t)
	cs := e.session(e.tokA, true)
	outside := filepath.Join(t.TempDir(), "secret.png")
	if err := os.WriteFile(outside, pngBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{outside, filepath.Join(e.outbox, "..", "app.db"), "../app.db"} {
		wantErr(t, e.call(cs, "send_media", map[string]any{"chat": chatA1, "path": p}), "not permitted")
	}
	wantErr(t, e.call(cs, "send_media", map[string]any{"chat": chatA1}), "exactly one of")
	wantErr(t, e.call(cs, "send_media", map[string]any{"chat": chatA1, "path": "a.png", "data_base64": "AAAA"}), "exactly one of")
	if e.snd.count() != 0 {
		t.Fatalf("sender called %+v", e.snd.all())
	}
	// Inside the outbox works.
	in := filepath.Join(e.outbox, "pic.png")
	if err := os.WriteFile(in, pngBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	if r := e.call(cs, "send_media", map[string]any{"chat": chatA1, "path": "pic.png", "caption": "cap"}); r.IsError {
		t.Fatalf("outbox send: %s", text(r))
	}
	s := e.snd.sends()
	if len(s) != 1 || s[0].Kind != "image" || s[0].Size != len(pngBytes) {
		t.Fatalf("sends %+v", s)
	}
}

func TestMCP_SendMediaDataOK(t *testing.T) {
	e := newEnv(t)
	e.saveMsg("R1", chatA1, "q", nil)
	cs := e.session(e.tokA, true)
	r := e.call(cs, "send_media", map[string]any{"chat": chatA1, "data_base64": base64.StdEncoding.EncodeToString(pngBytes),
		"filename": "x.png", "caption": "look", "reply_to": "R1"})
	var out struct {
		MessageID string `json:"message_id"`
	}
	decode(t, r, &out)
	if out.MessageID != "SENT2" {
		t.Fatalf("out %+v", out)
	}
	s := e.snd.sends()
	if len(s) != 1 || s[0].Kind != "image" || s[0].Mime != "image/png" || s[0].Caption != "look" || s[0].ReplyTo != "R1" {
		t.Fatalf("sends %+v", s)
	}
	wantErr(t, e.call(cs, "send_media", map[string]any{"chat": chatA1, "data_base64": "!!!notbase64"}), "invalid")
}

func TestMCP_ReplyToOtherChatDenied(t *testing.T) {
	e := newEnv(t)
	e.saveMsg("G1", groupA1, "group msg", nil) // allowed chat, but a different one
	e.saveMsg("B1", chatB1, "foreign", nil)
	cs := e.session(e.tokA, true)
	wantErr(t, e.call(cs, "send_message", map[string]any{"chat": chatA1, "text": "x", "reply_to": "G1"}), "same chat")
	wantErr(t, e.call(cs, "send_message", map[string]any{"chat": chatA1, "text": "x", "reply_to": "B1"}), "message not found")
	if e.snd.count() != 0 {
		t.Fatalf("sender called %+v", e.snd.all())
	}
	if r := e.call(cs, "send_message", map[string]any{"chat": groupA1, "text": "x", "reply_to": "G1"}); r.IsError {
		t.Fatalf("reply: %s", text(r))
	}
	if s := e.snd.sends(); len(s) != 1 || s[0].ReplyTo != "G1" {
		t.Fatalf("sends %+v", s)
	}
}

func TestMCP_KillSwitch(t *testing.T) {
	e := newEnv(t)
	e.saveMsg("K1", chatA1, "x", nil)
	cs := e.session(e.tokA, true)
	e.lim.SetKill(true)
	wantErr(t, e.call(cs, "send_message", map[string]any{"chat": chatA1, "text": "x"}), "sending is paused (kill switch)")
	wantErr(t, e.call(cs, "send_reaction", map[string]any{"message_id": "K1", "emoji": "👍"}), "sending is paused (kill switch)")
	wantErr(t, e.call(cs, "send_media", map[string]any{"chat": chatA1, "data_base64": base64.StdEncoding.EncodeToString(pngBytes)}), "sending is paused (kill switch)")
	wantErr(t, e.call(cs, "mark_read", map[string]any{"message_id": "K1"}), "sending is paused (kill switch)")
	if e.snd.count() != 0 {
		t.Fatalf("sender called %+v", e.snd.all())
	}
	e.lim.SetKill(false)
	if r := e.call(cs, "send_message", map[string]any{"chat": chatA1, "text": "x"}); r.IsError {
		t.Fatal(text(r))
	}
}

func TestMCP_MarkReadNoLimiter(t *testing.T) {
	e := newEnv(t)
	e.saveMsg("R1", chatA1, "x", nil)
	cs := e.session(e.tokA, true)
	for i := 0; i < 6; i++ {
		e.call(cs, "send_message", map[string]any{"chat": chatA1, "text": "x"})
	}
	wantErr(t, e.call(cs, "send_message", map[string]any{"chat": chatA1, "text": "x"}), "rate limited")
	for i := 0; i < 3; i++ {
		if r := e.call(cs, "mark_read", map[string]any{"message_id": "R1"}); r.IsError {
			t.Fatalf("mark_read: %s", text(r))
		}
	}
	var reads int
	for _, c := range e.snd.sends() {
		if c.Op == "read" && c.Target == "R1" && c.Chat == chatA1 {
			reads++
		}
	}
	if reads != 3 {
		t.Fatalf("reads %d", reads)
	}
}

func TestMCP_AuditDetailHasNoText(t *testing.T) {
	e := newEnv(t)
	e.saveMsg("T1", chatA1, "x", nil)
	cs := e.session(e.tokA, true)
	const secret = "secret-text-123"
	e.call(cs, "send_message", map[string]any{"chat": chatA1, "text": secret})
	e.call(cs, "send_message", map[string]any{"chat": chatX, "text": secret})
	e.call(cs, "send_media", map[string]any{"chat": chatA1, "data_base64": base64.StdEncoding.EncodeToString(pngBytes), "caption": secret})
	b64 := base64.StdEncoding.EncodeToString([]byte(secret))
	e.call(cs, "send_media", map[string]any{"chat": chatA1, "data_base64": b64, "caption": secret})
	e.call(cs, "send_message", map[string]any{"chat": chatA1, "text": strings.Repeat(secret, 400)}) // too long
	e.call(cs, "send_reaction", map[string]any{"message_id": "T1", "emoji": secret})
	all, err := e.db.ListAudit(context.Background(), store.AuditFilter{Limit: 1000})
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range all {
		row := a.Actor + a.Action + a.Target + a.Result + a.Detail
		if strings.Contains(row, secret) || strings.Contains(row, b64) || strings.Contains(row, e.tokA) {
			t.Fatalf("audit row leaks content: %+v", a)
		}
	}
}

func TestMCP_GetMediaImageContent(t *testing.T) {
	e := newEnv(t)
	e.saveMsg("IMG1", chatA1, "", &model.Media{Kind: "image", Mime: "image/png", Size: int64(len(pngBytes)), Raw: []byte{1, 2, 3}})
	e.saveMsg("TXT1", chatA1, "plain", nil)
	cs := e.session(e.tokA, true)
	r := e.call(cs, "get_media", map[string]any{"message_id": "IMG1"})
	if r.IsError {
		t.Fatalf("get_media: %s", text(r))
	}
	var img *mcp.ImageContent
	for _, c := range r.Content {
		if ic, ok := c.(*mcp.ImageContent); ok {
			img = ic
		}
	}
	if img == nil || img.MIMEType != "image/png" || !bytes.Equal(img.Data, pngBytes) {
		t.Fatalf("no/bad image content: %+v", r.Content)
	}
	if e.md.count() != 1 {
		t.Fatalf("download calls %d", e.md.count())
	}
	// Second call uses the stored path.
	e.call(cs, "get_media", map[string]any{"message_id": "IMG1"})
	if e.md.count() != 1 {
		t.Fatalf("download calls %d", e.md.count())
	}
	wantErr(t, e.call(cs, "get_media", map[string]any{"message_id": "TXT1"}), "no media")
	// Non-image: path + meta JSON.
	e.saveMsg("DOC1", chatA1, "", &model.Media{Kind: "document", Mime: "application/pdf", Size: 10, Raw: []byte{1}})
	var meta struct {
		Path string `json:"path"`
		Mime string `json:"mime"`
		Kind string `json:"kind"`
		Size int64  `json:"size"`
	}
	decode(t, e.call(cs, "get_media", map[string]any{"message_id": "DOC1"}), &meta)
	if meta.Path == "" || meta.Kind != "document" || meta.Mime != "application/pdf" {
		t.Fatalf("meta %+v", meta)
	}
}

func TestMCP_ForeignMonitorNotFound(t *testing.T) {
	e := newEnv(t)
	csB := e.session(e.tokB, true)
	var om struct {
		MonitorID string `json:"monitor_id"`
	}
	decode(t, e.call(csB, "open_monitor", map[string]any{"project_id": e.p2.ID}), &om)
	csA := e.session(e.tokA, true)
	wantErr(t, e.call(csA, "wait_for_messages", map[string]any{"monitor_id": om.MonitorID, "timeout_s": 1}), "monitor not found")
	wantErr(t, e.call(csA, "close_monitor", map[string]any{"monitor_id": om.MonitorID}), "monitor not found")
	if len(e.hub.Active()) != 1 {
		t.Fatal("foreign close must not close B's monitor")
	}
}

func (e *env) assertNoSends(t *testing.T) {
	t.Helper()
	if s := e.snd.sends(); len(s) != 0 {
		t.Fatalf("sender called: %+v", s)
	}
	on, off := 0, 0
	for _, c := range e.snd.all() {
		if c.Op == "typing" {
			if c.On {
				on++
			} else {
				off++
			}
		}
	}
	if on != off {
		t.Fatalf("typing not switched off: on=%d off=%d", on, off)
	}
}

func TestMCP_KillSwitchDuringJitter(t *testing.T) {
	e := newEnv(t)
	cs := e.session(e.tokA, true)
	e.setSleepHook(func() { e.lim.SetKill(true) })
	wantErr(t, e.call(cs, "send_message", map[string]any{"chat": chatA1, "text": "x"}), "sending is paused (kill switch)")
	e.assertNoSends(t)
	if a := e.lastAudit("agent-a", "send_message"); a.Result != "denied" {
		t.Fatalf("audit %+v", a)
	}
}

func TestMCP_RevokeDuringJitter(t *testing.T) {
	e := newEnv(t)
	cs := e.session(e.tokA, true)
	e.setSleepHook(func() {
		if err := e.db.RevokeAgent(context.Background(), e.agentA.ID); err != nil {
			t.Error(err)
		}
	})
	wantErr(t, e.call(cs, "send_message", map[string]any{"chat": chatA1, "text": "x"}), "agent revoked")
	e.assertNoSends(t)
	if a := e.lastAudit("agent-a", "send_message"); a.Result != "denied" {
		t.Fatalf("audit %+v", a)
	}
}

func TestMCP_UngrantDuringJitter(t *testing.T) {
	e := newEnv(t)
	e.saveMsg("U1", chatA1, "x", nil)
	cs := e.session(e.tokA, true)
	e.setSleepHook(func() {
		if err := e.db.ArchiveProject(context.Background(), e.p1.ID); err != nil {
			t.Error(err)
		}
	})
	wantErr(t, e.call(cs, "send_message", map[string]any{"chat": chatA1, "text": "x"}), "not permitted")
	e.assertNoSends(t)
	// Reaction target re-check too (project already archived: resolved as not found up front).
	wantErr(t, e.call(cs, "send_reaction", map[string]any{"message_id": "U1", "emoji": "👍"}), "message not found")
	e.assertNoSends(t)
}

func TestMCP_UngrantReplyDuringJitter(t *testing.T) {
	e := newEnv(t)
	e.saveMsg("R1", chatA1, "x", nil)
	cs := e.session(e.tokA, true)
	e.setSleepHook(func() {
		if _, err := e.db.W.ExecContext(context.Background(), `DELETE FROM agent_projects WHERE agent_id=?`, e.agentA.ID); err != nil {
			t.Error(err)
		}
	})
	wantErr(t, e.call(cs, "send_reaction", map[string]any{"message_id": "R1", "emoji": "👍"}), "not")
	e.assertNoSends(t)
}

func TestMCP_WaitUngrantedMidWait(t *testing.T) {
	e := newEnv(t)
	cs := e.session(e.tokA, true)
	var om struct {
		MonitorID string `json:"monitor_id"`
	}
	decode(t, e.call(cs, "open_monitor", map[string]any{"project_id": e.p1.ID}), &om)
	done := make(chan *mcp.CallToolResult, 1)
	go func() {
		r, _ := e.callErr(cs, "wait_for_messages", map[string]any{"monitor_id": om.MonitorID, "timeout_s": 10})
		done <- r
	}()
	time.Sleep(150 * time.Millisecond)
	if _, err := e.db.W.ExecContext(context.Background(), `DELETE FROM agent_projects WHERE agent_id=? AND project_id=?`, e.agentA.ID, e.p1.ID); err != nil {
		t.Fatal(err)
	}
	e.hub.Publish(model.Event{ID: "SECRET1", Chat: chatA1, Sender: chatA1, Type: "text", Text: "leak", TS: time.Now()}, []string{e.p1.ID})
	select {
	case r := <-done:
		if r == nil {
			t.Fatal("transport error")
		}
		wantErr(t, r, "monitor closed: access revoked")
		if strings.Contains(text(r), "SECRET1") {
			t.Fatal("event delivered after ungrant")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("wait did not end")
	}
	if a := e.lastAudit("agent-a", "wait_for_messages"); a.Result != "denied" {
		t.Fatalf("audit %+v", a)
	}
	if len(e.hub.Active()) != 0 {
		t.Fatal("monitor not closed")
	}
}

func rawReq(t *testing.T, url string, mod func(*http.Request)) int {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPost, url, strings.NewReader(initBody))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	mod(req)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

func TestMCP_OriginRejectedNoAudit(t *testing.T) {
	e := newEnv(t)
	for _, tok := range []string{"", "wag_bad", e.tokA} {
		code := rawReq(t, e.srv.URL, func(r *http.Request) {
			r.Header.Set("Origin", "http://localhost:3000")
			if tok != "" {
				r.Header.Set("Authorization", "Bearer "+tok)
			}
		})
		if code != http.StatusForbidden {
			t.Fatalf("status %d", code)
		}
	}
	all, _ := e.db.ListAudit(context.Background(), store.AuditFilter{Limit: 100})
	if len(all) != 0 {
		t.Fatalf("audit rows written: %+v", all)
	}
}

func TestMCP_BadHost403(t *testing.T) {
	e := newEnv(t)
	for _, host := range []string{"evil.example", "evil.example:80", "127.0.0.2:1"} {
		code := rawReq(t, e.srv.URL, func(r *http.Request) {
			r.Host = host
			r.Header.Set("Authorization", "Bearer "+e.tokA)
		})
		if code != http.StatusForbidden {
			t.Fatalf("host %s: status %d", host, code)
		}
	}
	code := rawReq(t, e.srv.URL, func(r *http.Request) {
		r.Host = strings.Replace(r.Host, "127.0.0.1", "localhost", 1)
		r.Header.Set("Authorization", "Bearer "+e.tokA)
	})
	if code != http.StatusOK {
		t.Fatalf("localhost host: status %d", code)
	}
	all, _ := e.db.ListAudit(context.Background(), store.AuditFilter{Limit: 100})
	if len(all) != 0 {
		t.Fatalf("audit rows written: %+v", all)
	}
}

func TestMCP_401Coalesced(t *testing.T) {
	e := newEnv(t)
	for i := 0; i < 100; i++ {
		tok := ""
		if i%2 == 0 {
			tok = "wag_bad"
		}
		if code := rawReq(t, e.srv.URL, func(r *http.Request) {
			if tok != "" {
				r.Header.Set("Authorization", "Bearer "+tok)
			}
		}); code != http.StatusUnauthorized {
			t.Fatalf("status %d", code)
		}
	}
	if n := len(e.audit("anonymous")); n < 1 || n > 2 {
		t.Fatalf("anonymous audit rows %d", n)
	}
	if err := e.db.RevokeAgent(context.Background(), e.agentB.ID); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 50; i++ {
		rawReq(t, e.srv.URL, func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+e.tokB) })
	}
	if n := len(e.audit("agent-b")); n < 1 || n > 2 {
		t.Fatalf("agent audit rows %d", n)
	}
}

func TestMCP_ToolPanicRecovered(t *testing.T) {
	e := newEnv(t)
	cs := e.session(e.tokA, true)
	e.snd.mu.Lock()
	e.snd.panicky = true
	e.snd.mu.Unlock()
	wantErr(t, e.call(cs, "send_message", map[string]any{"chat": chatA1, "text": "x"}), "internal error")
	if a := e.lastAudit("agent-a", "send_message"); a.Result != "error" {
		t.Fatalf("audit %+v", a)
	}
	e.assertNoSends(t)
	// Server still works.
	if r := e.call(cs, "list_projects", nil); r.IsError {
		t.Fatal(text(r))
	}
}

func TestMCP_TrimmedProjectID(t *testing.T) {
	e := newEnv(t)
	cs := e.session(e.tokA, true)
	var om struct {
		MonitorID string `json:"monitor_id"`
	}
	decode(t, e.call(cs, "open_monitor", map[string]any{"project_id": " " + e.p1.ID + " "}), &om)
	if a := e.hub.Active(); len(a) != 1 || a[0].ProjectID != e.p1.ID {
		t.Fatalf("monitor project %+v", a)
	}
	if r := e.call(cs, "get_history", map[string]any{"project_id": " " + e.p1.ID, "chat": chatA1}); r.IsError {
		t.Fatal(text(r))
	}
}

func TestMCP_ReplyTargetInvisibleDuringJitter(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	const lid = "777000111@lid"
	if err := e.db.PutLIDMapping(ctx, lid, chatA1); err != nil {
		t.Fatal(err)
	}
	// Stored under the LID chat; canonicalizes to chatA1 (allowed).
	e.saveMsg("RL", lid, "quoted", nil)
	cs := e.session(e.tokA, true)
	e.setSleepHook(func() {
		// The reply target's chat now resolves outside the agent's projects; chatA1 stays allowed.
		if err := e.db.PutLIDMapping(ctx, lid, chatX); err != nil {
			t.Error(err)
		}
	})
	r := e.call(cs, "send_message", map[string]any{"chat": chatA1, "text": "x", "reply_to": "RL"})
	if !r.IsError || text(r) != "message not found" {
		t.Fatalf("want exactly %q, got error=%v %q", "message not found", r.IsError, text(r))
	}
	e.assertNoSends(t)
	if a := e.lastAudit("agent-a", "send_message"); a.Result != "denied" {
		t.Fatalf("audit %+v", a)
	}
}

func TestMCP_KillDuringAuditAttempt(t *testing.T) {
	e := newEnv(t)
	e.saveMsg("K1", chatA1, "x", nil)
	cs := e.session(e.tokA, true)
	hook := func() { e.lim.SetKill(true) }
	e.srvInt.afterAttempt.Store(&hook)
	wantErr(t, e.call(cs, "send_message", map[string]any{"chat": chatA1, "text": "x"}), "sending is paused (kill switch)")
	e.lim.SetKill(false)
	wantErr(t, e.call(cs, "mark_read", map[string]any{"message_id": "K1"}), "sending is paused (kill switch)")
	e.assertNoSends(t)
	var attempts int
	for _, a := range e.audit("agent-a") {
		if a.Action == "send_attempt" {
			attempts++
			if a.Result != "attempt" {
				t.Fatalf("attempt row %+v", a)
			}
		}
	}
	if attempts != 2 {
		t.Fatalf("attempt rows %d", attempts)
	}
}

// An OAuth access token that expires during a long wait_for_messages must not look like a
// revocation: the wait finishes normally and the monitor stays open. A revoked OAuth agent
// still loses access at once.
func TestMCP_OAuthAccessTokenExpiresMidWait(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	ag, err := e.db.CreateLinkedAgent(ctx, "oauth-agent", false, []string{e.p1.ID}, store.AuthOAuth, "Claude Code")
	if err != nil {
		t.Fatal(err)
	}
	// Valid for ~1.5 s from now.
	tp, err := e.db.IssueTokens(ctx, ag.ID, "c", time.Now().Add(-time.Hour+1500*time.Millisecond), time.Hour, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	cs := e.session(tp.Access, true)
	var om struct {
		MonitorID string `json:"monitor_id"`
	}
	decode(t, e.call(cs, "open_monitor", map[string]any{"project_id": e.p1.ID}), &om)
	r := e.call(cs, "wait_for_messages", map[string]any{"monitor_id": om.MonitorID, "timeout_s": 3})
	if r.IsError {
		t.Fatalf("wait after access token expiry: %s", text(r))
	}
	if n := len(e.hub.Active()); n != 1 {
		t.Fatalf("monitor closed after token expiry: %d active", n)
	}
	// Expired token on a new request: 401 (the client refreshes).
	resp := postRaw(t, e.srv.URL, tp.Access, "", initBody)
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expired token: %d", resp.StatusCode)
	}
}

// Every send the limiter counted triggers AfterSend (the app persists the day window there);
// refused sends do not.
func TestMCP_AfterSendPersistsLimiter(t *testing.T) {
	e := newEnv(t)
	cs := e.session(e.tokA, true)
	if r := e.call(cs, "send_message", map[string]any{"chat": chatA1, "text": "hi"}); r.IsError {
		t.Fatal(text(r))
	}
	if n := e.afterSends.Load(); n != 1 {
		t.Fatalf("after sends %d", n)
	}
	wantErr(t, e.call(cs, "send_message", map[string]any{"chat": chatB1, "text": "hi"}), "not permitted")
	if n := e.afterSends.Load(); n != 1 {
		t.Fatalf("refused send counted: %d", n)
	}
}

// Kill switch with "also block reading": every tool but hello is refused and audited, and a
// pending wait_for_messages hands out no events. Without the setting reading continues.
func TestMCP_KillSwitchBlocksReading(t *testing.T) {
	e := newEnv(t)
	cs := e.session(e.tokA, true)
	var om struct {
		MonitorID string `json:"monitor_id"`
	}
	decode(t, e.call(cs, "open_monitor", map[string]any{"project_id": e.p1.ID}), &om)

	e.lim.SetKill(true) // default: reading continues
	if r := e.call(cs, "get_history", map[string]any{"project_id": e.p1.ID, "chat": chatA1}); r.IsError {
		t.Fatalf("reading blocked by default: %s", text(r))
	}

	e.lim.SetBlockReads(true)
	for _, tool := range []struct {
		name string
		args map[string]any
	}{
		{"list_projects", nil},
		{"get_history", map[string]any{"project_id": e.p1.ID, "chat": chatA1}},
		{"open_monitor", map[string]any{"project_id": e.p1.ID}},
		{"wait_for_messages", map[string]any{"monitor_id": om.MonitorID, "timeout_s": 1}},
		{"get_media", map[string]any{"message_id": "X"}},
		{"send_message", map[string]any{"chat": chatA1, "text": "x"}},
	} {
		wantErr(t, e.call(cs, tool.name, tool.args), "Agent access is paused by the owner.")
		if a := e.lastAudit("agent-a", tool.name); a.Result != "denied" {
			t.Fatalf("%s audit %+v", tool.name, a)
		}
	}
	if r := e.call(cs, "hello", map[string]any{"client": "t", "purpose": "p"}); r.IsError {
		t.Fatalf("hello refused: %s", text(r))
	}
	e.assertNoSends(t)

	// A wait already pending when reading is paused returns no events.
	e.lim.SetKill(false)
	done := make(chan *mcp.CallToolResult, 1)
	go func() {
		r, _ := e.callErr(cs, "wait_for_messages", map[string]any{"monitor_id": om.MonitorID, "timeout_s": 10})
		done <- r
	}()
	time.Sleep(100 * time.Millisecond)
	e.lim.SetKill(true)
	e.hub.Publish(model.Event{ID: "E1", Chat: chatA1, Sender: chatA1, Type: "text", Text: "hi", TS: time.Now()}, []string{e.p1.ID})
	select {
	case r := <-done:
		wantErr(t, r, "Agent access is paused by the owner.")
	case <-time.After(5 * time.Second):
		t.Fatal("wait did not return")
	}
	// Turning the kill switch off restores reading.
	e.lim.SetKill(false)
	if r := e.call(cs, "list_projects", nil); r.IsError {
		t.Fatal(text(r))
	}
}
