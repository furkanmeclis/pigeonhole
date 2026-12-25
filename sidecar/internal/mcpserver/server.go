// Package mcpserver is the MCP (Model Context Protocol) server: the only surface AI agents
// touch. It authenticates every HTTP request by bearer token, binds MCP sessions to the
// agent that created them, requires a hello per session, scopes every read and write to
// the agent's granted (non-archived) projects, enforces send limits and audits every call.
package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rs/zerolog"
	"go.mau.fi/whatsmeow/types"

	"github.com/furkanmeclis/pigeonhole/sidecar/internal/histfill"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/limits"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/model"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/monitor"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/oauth"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/privacy"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/quiet"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/store"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/wa"
)

// GateAPI is the subset of *gate.Gate used here.
type GateAPI interface {
	Canonical(ctx context.Context, jid types.JID) (types.JID, bool)
	Projects(ctx context.Context, chat types.JID) []string
	CanSend(agentProjects []string, chat types.JID) bool
}

// MediaDownloader downloads a message's media (implemented by *wa.Client).
// The caller (this package) has already checked that ev.Chat is allowed.
type MediaDownloader interface {
	DownloadMedia(ctx context.Context, ev model.Event, mediaDir string) (string, error)
}

// Deps are the server's collaborators.
type Deps struct {
	Store     *store.DB
	Gate      GateAPI
	Hub       *monitor.Hub
	Limiter   *limits.Limiter
	Sender    wa.Sender
	Media     MediaDownloader
	MediaDir  string
	OutboxDir string
	Clock     func() time.Time // nil = time.Now (session idle tracking)
	Log       zerolog.Logger

	// Sleep waits d or until ctx is done (jitter between sends). nil = ctx-aware sleep.
	Sleep func(ctx context.Context, d time.Duration) error
	// RevokePoll is how often a pending wait_for_messages re-validates the agent's token.
	// <= 0 means 2s.
	RevokePoll time.Duration
	// Limits reports the current limiter caps for hello. nil = limits.DefaultConfig.
	Limits func() limits.Config
	// AfterSend, if set, runs after every outbound action the limiter counted (whether or
	// not WhatsApp accepted it). The app persists the account/day window there, so a
	// restart cannot reset the daily cap.
	AfterSend func()
	// Transcriber is the transcription extension (*transcribe.Manager); nil = unavailable.
	Transcriber Transcriber
	// Redact returns the sensitive-data masking configuration (privacy.Load); nil = never mask.
	Redact func(ctx context.Context) privacy.Config
	// Keywords is the keyword alerts extension (*alerts.Alerter); nil = off.
	Keywords Keywords
	// History asks the linked phone for older messages (*histfill.Filler); nil = fetch_history
	// answers that it is unavailable.
	History HistoryFiller
	// Quiet returns the quiet hours configuration (quiet.Load); nil = sending always open.
	Quiet func(ctx context.Context) quiet.Config
	// OnQueue, if set, runs after the send queue changed (queued, sent, expired, failed).
	OnQueue func()
}

// Keywords tags replayed events with keyword alerts and tells whether alerts are on.
type Keywords interface {
	AlertFor(ev model.Event, projectID string) *model.Alert
	Active(projectIDs []string) bool
}

// HistoryFiller sends on-demand history requests for an allowed chat.
type HistoryFiller interface {
	Start(ctx context.Context, chat types.JID, since time.Time, actor string) (histfill.Status, error)
}

// Transcriber queues transcriptions and tells whether the extension applies to projects.
type Transcriber interface {
	Enqueue(ctx context.Context, chat, id string) error
	Enabled(projectIDs []string) bool
}

const (
	serverName    = "pigeonhole"
	serverVersion = "0.0.1"
	// sessionIdle is how long an unused MCP session (and its hello state) is kept.
	sessionIdle = time.Hour
	// maxBody bounds request bodies: 16 MB media as base64 plus JSON overhead.
	maxBody = 24 << 20
)

const instructions = `Pigeonhole: scoped access to the user's WhatsApp chats.
1) Call hello(client, purpose) first in every session.
2) list_projects shows the projects and chats you may use. Use the ` + "`chat`" + ` value from list_projects as is.
3) To follow new messages: open_monitor(project_id), then loop wait_for_messages(monitor_id); close_monitor when done.
   Keep the cursor of the last wait_for_messages: if the monitor expired (10 minutes idle), call open_monitor with since=<cursor> so no message is lost.
4) To read a period: get_history(project_id, chat, days=7). If older messages were never stored, fetch_history(chat, days) asks the phone for them; wait for history_filled on your monitor, then call get_history again.
You can only see and write to chats of your granted projects; sends are rate limited and audited.
---
Pigeonhole: kullanıcının WhatsApp sohbetlerine kapsamlı erişim.
1) Her oturumda önce hello(client, purpose) çağırın.
2) list_projects kullanabileceğiniz proje ve sohbetleri gösterir. list_projects içindeki ` + "`chat`" + ` değerini olduğu gibi kullanın.
3) Yeni mesajları izlemek için: open_monitor(project_id), ardından döngüde wait_for_messages(monitor_id); bitince close_monitor.
   Son wait_for_messages yanıtındaki cursor değerini saklayın: monitör süresi dolduysa (10 dakika boşta) open_monitor'u since=<cursor> ile çağırın, mesaj kaçmaz.
4) Bir dönemi okumak için: get_history(project_id, chat, days=7). Eski mesajlar hiç saklanmadıysa fetch_history(chat, days) onları telefondan ister; monitörde history_filled olayını bekleyin, sonra get_history'yi yeniden çağırın.
Yalnız yetkili projelerinizin sohbetlerini görür ve yazabilirsiniz; gönderimler sınırlı ve kayıt altındadır.`

type ctxKey int

const (
	agentCtxKey ctxKey = iota
	tokenCtxKey
	auditCtxKey
)

type sessState struct {
	agentID string
	hello   bool
	last    time.Time
}

// Server holds per-session state. Use New.
type Server struct {
	d         Deps
	mu        sync.Mutex
	sess      map[string]*sessState
	lastSweep time.Time
	denies    map[string]*denyState // auth-denial audit coalescing, keyed by actor

	// afterAttempt is a test seam run right after the send_attempt audit row is written.
	afterAttempt atomic.Pointer[func()]

	txMu    sync.Mutex
	txCalls map[string][]time.Time // agent id -> transcribe calls in the last hour
	txNow   func() time.Time       // test seam; nil = time.Now

	fhMu    sync.Mutex
	fhCalls map[string][]time.Time // agent id -> fetch_history requests in the last hour

	queueMu   sync.Mutex    // one queue pass at a time
	queueWake chan struct{} // wakes RunQueue
}

// denyState coalesces auth-denial audit rows: at most one row per actor per minute.
type denyState struct {
	last    time.Time
	pending int
}

const denyAuditEvery = time.Minute

// New builds the MCP HTTP handler (streamable HTTP, stateful sessions).
func New(d Deps) http.Handler {
	h, _ := NewServer(d)
	return h
}

// NewServer is New, also returning the server for its background work (RunQueue, WakeQueue,
// QuietState).
func NewServer(d Deps) (http.Handler, *Server) {
	if d.Clock == nil {
		d.Clock = time.Now
	}
	if d.Sleep == nil {
		d.Sleep = sleepCtx
	}
	if d.RevokePoll <= 0 {
		d.RevokePoll = 2 * time.Second
	}
	if d.Limits == nil {
		d.Limits = limits.DefaultConfig
	}
	s := &Server{d: d, sess: map[string]*sessState{}, denies: map[string]*denyState{}, queueWake: make(chan struct{}, 1)}

	ms := newMCP(nil)
	s.registerTools(ms)
	ms.AddReceivingMiddleware(s.toolGate)

	h := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return ms }, &mcp.StreamableHTTPOptions{
		SessionTimeout:      sessionIdle,
		MaxRequestBodyBytes: maxBody,
	})
	// The SDK bearer middleware only relays the already-verified agent into the MCP request
	// (TokenInfo.UserID also makes the SDK reject cross-user session use, as a backstop).
	bearer := auth.RequireBearerToken(func(ctx context.Context, _ string, _ *http.Request) (*auth.TokenInfo, error) {
		ag, ok := ctx.Value(agentCtxKey).(store.Agent)
		if !ok {
			return nil, auth.ErrInvalidToken
		}
		tok, _ := ctx.Value(tokenCtxKey).(string)
		return &auth.TokenInfo{UserID: ag.ID, Extra: map[string]any{"agent": ag, "token": tok}}, nil
	}, &auth.RequireBearerTokenOptions{AllowMissingExpiration: true})
	return &authHandler{s: s, next: bearer(h)}, s
}

// Stub is an MCP server with the same handshake and tools as Pigeonhole, but without any data:
// every tool call is refused with the text from message. The stdio bridge answers with it
// while the owner has not approved the connection yet.
func Stub(message func() string) *mcp.Server {
	// Pigeonhole's sessions are stateful, which the SDK serves only below this version. A client
	// that agreed on a newer one here could not go on with Pigeonhole.
	versions := slices.DeleteFunc(mcp.SupportedProtocolVersions(), func(v string) bool { return v >= "2026-07-28" })
	ms := newMCP(versions)
	(&Server{}).registerTools(ms)
	ms.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			if method == "tools/call" {
				return errResult(message()), nil
			}
			return next(ctx, method, req)
		}
	})
	return ms
}

// newMCP builds the server; versions nil = all that the transport can serve.
func newMCP(versions []string) *mcp.Server {
	return mcp.NewServer(&mcp.Implementation{Name: serverName, Version: serverVersion},
		&mcp.ServerOptions{Instructions: instructions, SupportedProtocolVersions: versions})
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// ---------------------------------------------------------------------------
// HTTP auth + session binding

type authHandler struct {
	s    *Server
	next http.Handler
}

func bearerToken(r *http.Request) string {
	f := strings.Fields(r.Header.Get("Authorization"))
	if len(f) != 2 || !strings.EqualFold(f[0], "bearer") {
		return ""
	}
	return f[1]
}

// loopbackHost reports whether the Host header names the local machine (any port).
func loopbackHost(host string) bool {
	h := host
	if hh, _, err := net.SplitHostPort(host); err == nil {
		h = hh
	}
	h = strings.TrimSuffix(strings.TrimPrefix(h, "["), "]")
	switch strings.ToLower(h) {
	case "127.0.0.1", "localhost", "::1":
		return true
	}
	return false
}

func (h *authHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s := h.s
	ctx := r.Context()
	// Browser and DNS-rebinding guards run before auth so they cannot flood the audit log.
	// MCP clients never send Origin; any Origin means a web page is calling.
	if r.Header.Get("Origin") != "" || !loopbackHost(r.Host) {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "forbidden"})
		return
	}
	// RFC 9728 challenge: lets MCP clients discover the OAuth endpoints (internal/oauth).
	challenge := `Bearer resource_metadata="` + oauth.ResourceMetadataURL(r) + `"`
	tok := bearerToken(r)
	if tok == "" {
		w.Header().Set("WWW-Authenticate", challenge)
		s.deny(ctx, w, "anonymous", "missing bearer token")
		return
	}
	ag, err := s.d.Store.AgentByToken(ctx, tok)
	if err != nil {
		w.Header().Set("WWW-Authenticate", `Bearer error="invalid_token", resource_metadata="`+oauth.ResourceMetadataURL(r)+`"`)
	}
	switch {
	case errors.Is(err, store.ErrRevoked):
		s.d.Hub.CloseAgent(ag.ID)
		s.forgetAgent(ag.ID)
		s.deny(ctx, w, ag.Name, "token revoked")
		return
	case errors.Is(err, store.ErrNotFound):
		s.deny(ctx, w, "anonymous", "invalid token")
		return
	case err != nil:
		s.d.Log.Error().Err(err).Msg("mcp: agent lookup failed")
		s.audit(ctx, store.Entry{Actor: "anonymous", Action: "auth", Result: "error", Detail: "agent lookup failed"})
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal"})
		return
	}
	sid := r.Header.Get("Mcp-Session-Id")
	if sid != "" && !s.bind(sid, ag.ID) {
		s.deny(ctx, w, ag.Name, "session belongs to another agent")
		return
	}
	ctx = context.WithValue(ctx, agentCtxKey, ag)
	ctx = context.WithValue(ctx, tokenCtxKey, tok)
	rw := &sidCapture{ResponseWriter: w, s: s, agentID: ag.ID, known: sid != ""}
	h.next.ServeHTTP(rw, r.WithContext(ctx))
	if sid != "" {
		if r.Method == http.MethodDelete {
			s.dropSession(sid)
		} else {
			s.touch(sid) // long GET/SSE streams count as activity when they end too
		}
	}
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func (s *Server) deny(ctx context.Context, w http.ResponseWriter, actor, reason string) {
	now := s.d.Clock()
	s.mu.Lock()
	st, ok := s.denies[actor]
	if !ok {
		if len(s.denies) > 1000 { // bounded: actors are "anonymous" or agent names
			clear(s.denies)
		}
		st = &denyState{}
		s.denies[actor] = st
	}
	st.pending++
	write := st.last.IsZero() || now.Sub(st.last) >= denyAuditEvery
	n := st.pending
	if write {
		st.last, st.pending = now, 0
	}
	s.mu.Unlock()
	if write {
		detail := reason
		if n > 1 {
			detail = fmt.Sprintf("auth denied ×%d (last: %s)", n, reason)
		}
		s.audit(ctx, store.Entry{Actor: actor, Action: "auth", Result: "denied", Detail: detail})
	}
	writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
}

// sidCapture binds a newly created MCP session id (response header) to the agent before
// the response reaches the client, so the session can never be claimed by another agent.
type sidCapture struct {
	http.ResponseWriter
	s       *Server
	agentID string
	known   bool
	wrote   bool
}

func (c *sidCapture) WriteHeader(code int) {
	if !c.wrote {
		c.wrote = true
		if !c.known {
			if sid := c.Header().Get("Mcp-Session-Id"); sid != "" {
				c.s.bind(sid, c.agentID)
			}
		}
	}
	c.ResponseWriter.WriteHeader(code)
}

func (c *sidCapture) Write(b []byte) (int, error) {
	if !c.wrote {
		c.WriteHeader(http.StatusOK)
	}
	return c.ResponseWriter.Write(b)
}

func (c *sidCapture) Flush() {
	if !c.wrote {
		c.WriteHeader(http.StatusOK)
	}
	if f, ok := c.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (c *sidCapture) Unwrap() http.ResponseWriter { return c.ResponseWriter }

// bind associates sid with agentID (first one wins) and reports whether agentID owns sid.
func (s *Server) bind(sid, agentID string) bool {
	now := s.d.Clock()
	s.mu.Lock()
	defer s.mu.Unlock()
	if now.Sub(s.lastSweep) >= time.Minute {
		s.lastSweep = now
		for k, v := range s.sess {
			if now.Sub(v.last) >= sessionIdle {
				delete(s.sess, k)
			}
		}
	}
	st, ok := s.sess[sid]
	if !ok {
		s.sess[sid] = &sessState{agentID: agentID, last: now}
		return true
	}
	if st.agentID != agentID {
		return false
	}
	st.last = now
	return true
}

func (s *Server) touch(sid string) {
	now := s.d.Clock()
	s.mu.Lock()
	if st, ok := s.sess[sid]; ok {
		st.last = now
	}
	s.mu.Unlock()
}

func (s *Server) dropSession(sid string) {
	s.mu.Lock()
	delete(s.sess, sid)
	s.mu.Unlock()
}

func (s *Server) forgetAgent(agentID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, v := range s.sess {
		if v.agentID == agentID {
			v.hello = false
		}
	}
}

func (s *Server) helloDone(sid, agentID string) bool {
	if sid == "" {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	st, ok := s.sess[sid]
	return ok && st.agentID == agentID && st.hello
}

func (s *Server) setHello(sid, agentID string) bool {
	if sid == "" {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	st, ok := s.sess[sid]
	if !ok {
		st = &sessState{agentID: agentID}
		s.sess[sid] = st
	}
	if st.agentID != agentID {
		return false
	}
	st.hello, st.last = true, s.d.Clock()
	return true
}

// ---------------------------------------------------------------------------
// Audit + hello gate (MCP receiving middleware)

type auditRec struct{ done bool }

func (s *Server) audit(ctx context.Context, e store.Entry) {
	if err := s.d.Store.Audit(context.WithoutCancel(ctx), e); err != nil {
		s.d.Log.Error().Err(err).Str("action", e.Action).Msg("mcp: audit write failed")
	}
}

func agentFrom(extra *mcp.RequestExtra) (store.Agent, string, bool) {
	if extra == nil || extra.TokenInfo == nil || extra.TokenInfo.Extra == nil {
		return store.Agent{}, "", false
	}
	ag, ok := extra.TokenInfo.Extra["agent"].(store.Agent)
	tok, _ := extra.TokenInfo.Extra["token"].(string)
	return ag, tok, ok && ag.ID != ""
}

func errResult(msg string) *mcp.CallToolResult {
	return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: msg}}}
}

func clip(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// toolGate wraps tools/call: it enforces hello and guarantees exactly one audit row per call,
// including calls the SDK rejects before reaching a handler (unknown tool, invalid arguments).
func (s *Server) toolGate(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (res mcp.Result, err error) {
		if method != "tools/call" {
			return next(ctx, method, req)
		}
		name := ""
		if ct, ok := req.(*mcp.CallToolRequest); ok && ct.Params != nil {
			name = clip(ct.Params.Name, 64)
		}
		ag, _, ok := agentFrom(req.GetExtra())
		if !ok {
			s.audit(ctx, store.Entry{Actor: "anonymous", Action: name, Result: "denied", Detail: "unauthenticated"})
			return errResult("unauthorized"), nil
		}
		sid := ""
		if sess := req.GetSession(); sess != nil {
			sid = sess.ID()
		}
		if name != "hello" && !s.helloDone(sid, ag.ID) {
			s.audit(ctx, store.Entry{Actor: ag.Name, Action: name, Result: "denied", Detail: "call hello first"})
			return errResult("call hello first"), nil
		}
		rec := &auditRec{}
		defer func() {
			if p := recover(); p != nil {
				// Never log the panic value: it may carry message content.
				s.d.Log.Error().Str("tool", name).Str("panic_type", fmt.Sprintf("%T", p)).
					Bytes("stack", debug.Stack()).Msg("mcp: tool panicked")
				if !rec.done {
					s.audit(ctx, store.Entry{Actor: ag.Name, Action: name, Result: "error", Detail: "internal error (panic)"})
				}
				res, err = errResult("internal error"), nil
			}
		}()
		res, err = next(context.WithValue(ctx, auditCtxKey, rec), method, req)
		if !rec.done {
			detail := "invalid arguments"
			if err != nil {
				detail = "unknown tool or protocol error"
			}
			s.audit(ctx, store.Entry{Actor: ag.Name, Action: name, Result: "error", Detail: detail})
		}
		return res, err
	}
}
