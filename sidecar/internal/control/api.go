// Package control is the local control surface for the Pigeonhole desktop UI: a JSON REST API
// with SSE streams (api.go) and the stdio <-> HTTP bridge used by MCP clients that only speak
// stdio (bridge.go).
//
// The control API is bound to 127.0.0.1 only, requires the per-launch X-Control-Token header
// on every request, rejects foreign Host headers (DNS rebinding) and foreign Origins.
package control

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rs/zerolog"
	"go.mau.fi/whatsmeow/types"

	"github.com/furkanmeclis/pigeonhole/sidecar/internal/clients"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/limits"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/monitor"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/oauth"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/quiet"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/store"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/wa"
)

// UserActor is the audit actor for every action taken through the control API.
const UserActor = "kullanıcı"

// WA is the subset of *wa.Client the control API uses.
type WA interface {
	Start(ctx context.Context) error
	State() wa.State
	QR() <-chan string
	Logout(ctx context.Context) error
	Groups(ctx context.Context) ([]wa.GroupInfo, error)
	CheckNumber(ctx context.Context, e164 string) (types.JID, error)
	// CheckUsername returns the account of a username (a LID if its number is hidden) and the
	// username without "@".
	CheckUsername(ctx context.Context, username, key string) (types.JID, string, error)
	// OnState callbacks run on whatsmeow's goroutine and must not block.
	OnState(fn func(wa.State))
	OwnPhone() string
	// ContactName is the locally known name of a contact (address book, push name), or "".
	ContactName(ctx context.Context, jid types.JID) string
}

// GateAPI is the subset of *gate.Gate the control API uses.
type GateAPI interface {
	Reload(ctx context.Context) error
	HeldCount() int
	Canonical(ctx context.Context, jid types.JID) (types.JID, bool)
}

// Connect is the OAuth connect broker (*oauth.Broker): pending agent connection requests that
// only the owner approves or denies, through this API.
type Connect interface {
	Pending() []oauth.View
	Approve(ctx context.Context, id, name string, canWrite bool, projectIDs []string) (store.Agent, error)
	Deny(id string) error
	ClientName(id string) string
	OnChange(fn func([]oauth.View))
}

// Deps are the API's collaborators.
type Deps struct {
	Store   *store.DB
	WA      WA
	Gate    GateAPI
	Hub     *monitor.Hub
	Limiter *limits.Limiter
	// Connect serves /api/connect-requests (nil: no requests, approvals answer 404).
	Connect Connect
	// Dropped reports how many events the ingest pipeline discarded (nil = 0).
	Dropped func() uint64
	// Token is the control token; requests must carry it in X-Control-Token. Must be non-empty.
	Token   string
	Version string
	Log     zerolog.Logger
	// Ctx is the process lifetime context, handed to WA.Start. nil = Background.
	Ctx context.Context
	// Heartbeat is the SSE heartbeat interval (<= 0: 15s).
	Heartbeat time.Duration
	// MonitorPoll is how often /api/events checks the open monitor count (<= 0: 2s).
	MonitorPoll time.Duration
	// Transcribe serves /api/extensions* (nil: those routes answer 404).
	Transcribe *TranscribeDeps
	// Shutdown is called by POST /api/shutdown (nil: 404). It stops the sidecar gracefully. The
	// desktop shell uses it on Windows, where there is no SIGTERM to send.
	Shutdown func()
	// Keywords receives keyword configuration changes (nil: stored only).
	Keywords KeywordsSink
	// QuietChanged runs after the quiet hours configuration changed (the app wakes the send
	// queue). nil: nothing.
	QuietChanged func()
	// Clock defaults to time.Now.
	Clock func() time.Time
	// Clients serves /api/clients (nil: those routes answer 503).
	Clients *clients.Manager
	// BridgePath is the absolute path of pigeonholed, written into stdio client configs.
	BridgePath string
}

// API is the control HTTP handler. Use New; call Close on shutdown.
type API struct {
	d   Deps
	h   http.Handler
	bus *bus // events for /api/events
	qrb *bus // events for /api/qr

	ext extState

	mu             sync.Mutex
	connectedSince *time.Time
	lastQR         string
	lastQuietOpen  *bool // last published quiet hours state (TickQuiet)

	mcpPort atomic.Int32

	stateCh    chan wa.State
	expiryWake chan struct{} // RunExpiry: a time limit changed
	stop       chan struct{}
	once       sync.Once
	wg         sync.WaitGroup
}

// New builds the API and starts its fan-out goroutines (state, QR).
func New(d Deps) *API {
	if d.Ctx == nil {
		d.Ctx = context.Background()
	}
	if d.Heartbeat <= 0 {
		d.Heartbeat = 15 * time.Second
	}
	if d.MonitorPoll <= 0 {
		d.MonitorPoll = 2 * time.Second
	}
	if d.Dropped == nil {
		d.Dropped = func() uint64 { return 0 }
	}
	if d.Clock == nil {
		d.Clock = time.Now
	}
	a := &API{d: d, bus: newBus(), qrb: newBus(), stateCh: make(chan wa.State, 1), expiryWake: make(chan struct{}, 1), stop: make(chan struct{})}
	if d.WA.State() == wa.Connected {
		now := time.Now()
		a.connectedSince = &now
	}
	// Never block whatsmeow: hand the state to our own goroutine.
	d.WA.OnState(a.pushState)
	d.Store.OnAudit(func(e store.Entry) { a.bus.pub(sseMsg{"audit", auditJSON(e)}) })
	if d.Connect != nil {
		d.Connect.OnChange(func(v []oauth.View) { a.bus.pub(connectMsg(v)) })
	}
	a.wg.Add(2)
	go a.stateLoop()
	go a.qrLoop()

	mux := http.NewServeMux()
	a.routes(mux)
	a.h = GuardHost(a.origin(a.auth(mux)))
	return a
}

// Close stops the fan-out goroutines and ends every open SSE stream.
func (a *API) Close() {
	a.once.Do(func() {
		close(a.stop)
		a.bus.close()
		a.qrb.close()
	})
	a.wg.Wait()
}

func (a *API) ServeHTTP(w http.ResponseWriter, r *http.Request) { a.h.ServeHTTP(w, r) }

// SetMCPPort records the port the MCP server listens on, reported by /api/status so the UI can
// build connection snippets.
func (a *API) SetMCPPort(p int) { a.mcpPort.Store(int32(p)) }

// pushState hands s to stateLoop without ever blocking (it runs on whatsmeow's goroutine).
// The channel holds one value and the latest state always wins: a stale unread state is
// replaced.
func (a *API) pushState(s wa.State) {
	for {
		select {
		case a.stateCh <- s:
			return
		default:
		}
		select {
		case <-a.stateCh: // drop the stale state
		default:
		}
	}
}

func (a *API) stateLoop() {
	defer a.wg.Done()
	for {
		select {
		case <-a.stop:
			return
		case s := <-a.stateCh:
			a.mu.Lock()
			switch s {
			case wa.Connected:
				if a.connectedSince == nil {
					now := time.Now()
					a.connectedSince = &now
				}
				a.lastQR = ""
			case wa.WaitingQR:
				a.connectedSince = nil
			default:
				a.connectedSince = nil
				if s == wa.LoggedOut {
					a.lastQR = ""
				}
			}
			a.mu.Unlock()
			m := sseMsg{"state", map[string]string{"state": s.String()}}
			a.bus.pub(m)
			a.qrb.pub(m)
		}
	}
}

func (a *API) qrLoop() {
	defer a.wg.Done()
	ch := a.d.WA.QR()
	for {
		select {
		case <-a.stop:
			return
		case code, ok := <-ch:
			if !ok {
				return
			}
			a.mu.Lock()
			a.lastQR = code
			a.mu.Unlock()
			a.qrb.pub(sseMsg{"qr", map[string]string{"code": code}})
		}
	}
}

// ---------------------------------------------------------------------------
// middleware

// GuardHost rejects requests whose Host header is not 127.0.0.1:<port> or localhost:<port>,
// where <port> is the port the request actually arrived on (DNS-rebinding guard).
func GuardHost(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		port := ""
		if la, ok := r.Context().Value(http.LocalAddrContextKey).(net.Addr); ok {
			if _, p, err := net.SplitHostPort(la.String()); err == nil {
				port = p
			}
		}
		h := strings.ToLower(r.Host)
		if port == "" || (h != "127.0.0.1:"+port && h != "localhost:"+port) {
			writeErr(w, http.StatusForbidden, "forbidden host")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// AllowedOrigins are the webview origins allowed to call the control API.
var AllowedOrigins = map[string]bool{
	"tauri://localhost":      true,
	"http://tauri.localhost": true,
	"http://localhost:1420":  true, // vite dev server
}

func (a *API) origin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		o := r.Header.Get("Origin")
		if o == "" {
			next.ServeHTTP(w, r)
			return
		}
		if !AllowedOrigins[o] {
			writeErr(w, http.StatusForbidden, "forbidden origin")
			return
		}
		h := w.Header()
		h.Set("Access-Control-Allow-Origin", o)
		h.Add("Vary", "Origin")
		if r.Method == http.MethodOptions {
			h.Set("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE")
			h.Set("Access-Control-Allow-Headers", "X-Control-Token, Content-Type")
			h.Set("Access-Control-Max-Age", "600")
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (a *API) auth(next http.Handler) http.Handler {
	want := []byte(a.d.Token)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got := []byte(r.Header.Get("X-Control-Token"))
		if len(want) == 0 || subtle.ConstantTimeCompare(got, want) != 1 {
			writeErr(w, http.StatusUnauthorized, "invalid control token")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// ---------------------------------------------------------------------------
// helpers

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}

const maxBody = 1 << 20

func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxBody)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
		return false
	}
	return true
}

func (a *API) audit(ctx context.Context, action, target, result, detail string) {
	if err := a.d.Store.Audit(ctx, store.Entry{Actor: UserActor, Action: action, Target: target, Result: result, Detail: detail}); err != nil {
		a.d.Log.Error().Err(err).Str("action", action).Msg("control: audit failed")
	}
}

func (a *API) internal(w http.ResponseWriter, err error, what string) {
	a.d.Log.Error().Err(err).Msg("control: " + what)
	writeErr(w, http.StatusInternalServerError, what+" failed")
}

// membershipChanged reloads the gate and closes the project's monitors so agents re-open
// them against the new membership. If the reload fails the gate denies everything (it fails
// closed) and the error is returned: the caller answers 500.
func (a *API) membershipChanged(ctx context.Context, projectID string) error {
	err := a.d.Gate.Reload(ctx)
	if err != nil {
		a.d.Log.Error().Err(err).Msg("control: gate reload failed; all chats denied until the next reload")
	}
	a.d.Hub.CloseProject(projectID)
	return err
}

func (a *API) routes(m *http.ServeMux) {
	m.HandleFunc("GET /api/status", a.status)
	m.HandleFunc("GET /api/qr", a.qr)
	m.HandleFunc("POST /api/connect", a.connect)
	m.HandleFunc("POST /api/logout", a.logout)
	m.HandleFunc("GET /api/projects", a.listProjects)
	m.HandleFunc("POST /api/projects", a.createProject)
	m.HandleFunc("POST /api/projects/{id}/archive", a.archive(true))
	m.HandleFunc("POST /api/projects/{id}/unarchive", a.archive(false))
	m.HandleFunc("POST /api/projects/{id}/members", a.addMember)
	m.HandleFunc("DELETE /api/projects/{id}/members/{jid}", a.removeMember)
	m.HandleFunc("GET /api/groups", a.groups)
	m.HandleFunc("POST /api/check-number", a.checkNumber)
	m.HandleFunc("POST /api/check-username", a.checkUsername)
	m.HandleFunc("GET /api/agents", a.listAgents)
	m.HandleFunc("POST /api/agents", a.createAgent)
	m.HandleFunc("POST /api/agents/{id}/revoke", a.revokeAgent)
	m.HandleFunc("PUT /api/agents/{id}/expiry", a.setAgentExpiry)
	m.HandleFunc("PUT /api/agents/{id}/projects", a.setAgentProjects)
	m.HandleFunc("GET /api/report", a.getReport)
	m.HandleFunc("GET /api/report/notify", a.getReportNotify)
	m.HandleFunc("PUT /api/report/notify", a.putReportNotify)
	m.HandleFunc("GET /api/connect-requests", a.listConnect)
	m.HandleFunc("POST /api/connect-requests/{id}/approve", a.approveConnect)
	m.HandleFunc("POST /api/connect-requests/{id}/deny", a.denyConnect)
	m.HandleFunc("GET /api/audit", a.listAudit)
	m.HandleFunc("GET /api/monitors", a.monitors)
	m.HandleFunc("GET /api/limits/usage", a.limitsUsage)
	m.HandleFunc("GET /api/settings", a.getSettings)
	m.HandleFunc("PUT /api/settings", a.putSettings)
	m.HandleFunc("POST /api/kill", a.kill)
	m.HandleFunc("GET /api/events", a.events)
	m.HandleFunc("POST /api/risk-ack", a.riskAck)
	m.HandleFunc("GET /api/quiet-hours", a.getQuiet)
	m.HandleFunc("PUT /api/quiet-hours", a.putQuiet)
	m.HandleFunc("GET /api/send-queue", a.listQueue)
	m.HandleFunc("POST /api/send-queue/{id}/cancel", a.cancelQueued)
	m.HandleFunc("POST /api/shutdown", a.shutdown)
	a.extensionRoutes(m)
	a.clientRoutes(m)
	m.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) { writeErr(w, http.StatusNotFound, "not found") })
}

// shutdown answers, then stops the process gracefully (the same path as SIGTERM).
func (a *API) shutdown(w http.ResponseWriter, r *http.Request) {
	if a.d.Shutdown == nil {
		writeErr(w, http.StatusNotFound, "not found")
		return
	}
	a.d.Log.Info().Msg("shutdown requested over the control API")
	w.WriteHeader(http.StatusAccepted)
	if f, ok := w.(http.Flusher); ok {
		f.Flush()
	}
	go a.d.Shutdown()
}

// ---------------------------------------------------------------------------
// status / connection

func (a *API) status(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	since := a.connectedSince
	a.mu.Unlock()
	ack, _, err := a.d.Store.GetSetting(r.Context(), "risk_ack")
	if err != nil {
		a.internal(w, err, "status")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"state":           a.d.WA.State().String(),
		"phone":           a.d.WA.OwnPhone(),
		"connected_since": since,
		"monitors":        len(a.d.Hub.Active()),
		"held":            a.d.Gate.HeldCount(),
		"dropped":         a.d.Dropped(),
		"kill":            a.d.Limiter.Killed(),
		"version":         a.d.Version,
		"risk_ack":        ack != "",
		"mcp_port":        int(a.mcpPort.Load()),
		"quiet":           quiet.Load(r.Context(), a.d.Store).StateAt(a.now()),
	})
}

func (a *API) connect(w http.ResponseWriter, r *http.Request) {
	switch s := a.d.WA.State(); s {
	case wa.Connected, wa.Connecting, wa.WaitingQR:
		writeJSON(w, http.StatusOK, map[string]string{"state": s.String()})
		return
	}
	if err := a.d.WA.Start(a.d.Ctx); err != nil {
		a.audit(r.Context(), "connect", "", "error", err.Error())
		writeErr(w, http.StatusBadGateway, "connect failed: "+err.Error())
		return
	}
	a.audit(r.Context(), "connect", "", "ok", "")
	writeJSON(w, http.StatusOK, map[string]string{"state": a.d.WA.State().String()})
}

func (a *API) logout(w http.ResponseWriter, r *http.Request) {
	if err := a.d.WA.Logout(r.Context()); err != nil {
		a.audit(r.Context(), "logout", "", "error", err.Error())
		if errors.Is(err, wa.ErrNotConnected) {
			writeErr(w, http.StatusConflict, "not connected")
			return
		}
		writeErr(w, http.StatusBadGateway, "logout failed: "+err.Error())
		return
	}
	a.audit(r.Context(), "logout", "", "ok", "")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (a *API) riskAck(w http.ResponseWriter, r *http.Request) {
	ts := time.Now().UTC().Format(time.RFC3339)
	if err := a.d.Store.SetSetting(r.Context(), "risk_ack", ts); err != nil {
		a.internal(w, err, "risk ack")
		return
	}
	a.audit(r.Context(), "risk_ack", "", "ok", ts)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (a *API) kill(w http.ResponseWriter, r *http.Request) {
	var in struct {
		On *bool `json:"on"`
	}
	if !decode(w, r, &in) {
		return
	}
	if in.On == nil {
		writeErr(w, http.StatusBadRequest, "missing field: on")
		return
	}
	v, detail := "0", "off"
	if *in.On {
		v, detail = "1", "on"
	}
	a.d.Limiter.SetKill(*in.On)
	if err := a.d.Store.SetSetting(r.Context(), "kill_switch", v); err != nil {
		a.audit(r.Context(), "kill_switch", "", "error", detail+" (not persisted)")
		a.internal(w, err, "kill switch persist")
		return
	}
	a.audit(r.Context(), "kill_switch", "", "ok", detail)
	writeJSON(w, http.StatusOK, map[string]bool{"on": *in.On})
}

// ---------------------------------------------------------------------------
// projects + members

type memberJSON struct {
	Kind        string    `json:"kind"`
	JID         string    `json:"jid"`
	PN          string    `json:"pn"`
	DisplayName string    `json:"display_name"`
	Username    string    `json:"username"`
	AddedAt     time.Time `json:"added_at"`
}

type projectJSON struct {
	ID        string       `json:"id"`
	Name      string       `json:"name"`
	Color     string       `json:"color"`
	Notes     string       `json:"notes"`
	CreatedAt time.Time    `json:"created_at"`
	Archived  bool         `json:"archived"`
	Members   []memberJSON `json:"members"`
}

func (a *API) findProject(ctx context.Context, id string) (store.Project, error) {
	ps, err := a.d.Store.ListProjects(ctx, true)
	if err != nil {
		return store.Project{}, err
	}
	for _, p := range ps {
		if p.ID == id {
			return p, nil
		}
	}
	return store.Project{}, store.ErrNotFound
}

func (a *API) listProjects(w http.ResponseWriter, r *http.Request) {
	ps, err := a.d.Store.ListProjects(r.Context(), true)
	if err != nil {
		a.internal(w, err, "list projects")
		return
	}
	out := make([]projectJSON, 0, len(ps))
	for _, p := range ps {
		ms, err := a.d.Store.ListMembers(r.Context(), p.ID)
		if err != nil {
			a.internal(w, err, "list members")
			return
		}
		pj := projectJSON{ID: p.ID, Name: p.Name, Color: p.Color, Notes: p.Notes, CreatedAt: p.CreatedAt, Archived: p.Archived, Members: []memberJSON{}}
		for _, m := range ms {
			pj.Members = append(pj.Members, memberJSON(m))
		}
		out = append(out, pj)
	}
	writeJSON(w, http.StatusOK, out)
}

func (a *API) createProject(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name  string `json:"name"`
		Color string `json:"color"`
		Notes string `json:"notes"`
	}
	if !decode(w, r, &in) {
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len(in.Name) > 100 || len(in.Color) > 32 || len(in.Notes) > 4000 {
		writeErr(w, http.StatusBadRequest, "name (1-100), color (<=32) and notes (<=4000) required/limited")
		return
	}
	p, err := a.d.Store.CreateProject(r.Context(), in.Name, in.Color)
	if err != nil {
		a.internal(w, err, "create project")
		return
	}
	if in.Notes != "" {
		if err := a.d.Store.SetProjectNotes(r.Context(), p.ID, in.Notes); err != nil {
			a.internal(w, err, "set project notes")
			return
		}
		p.Notes = in.Notes
	}
	a.audit(r.Context(), "project.create", p.ID, "ok", "name="+p.Name)
	writeJSON(w, http.StatusCreated, projectJSON{ID: p.ID, Name: p.Name, Color: p.Color, Notes: p.Notes, CreatedAt: p.CreatedAt, Members: []memberJSON{}})
}

func (a *API) archive(on bool) http.HandlerFunc {
	action, fn := "project.unarchive", a.d.Store.UnarchiveProject
	if on {
		action, fn = "project.archive", a.d.Store.ArchiveProject
	}
	return func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if err := fn(r.Context(), id); err != nil {
			if errors.Is(err, store.ErrNotFound) {
				writeErr(w, http.StatusNotFound, "project not found")
				return
			}
			a.internal(w, err, action)
			return
		}
		reloadErr := a.membershipChanged(r.Context(), id)
		a.audit(r.Context(), action, id, "ok", "")
		if reloadErr != nil {
			a.internal(w, reloadErr, "gate reload")
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	}
}

func waErrStatus(err error) int {
	switch {
	case errors.Is(err, wa.ErrNotOnWhatsApp), errors.Is(err, wa.ErrBadNumber),
		errors.Is(err, wa.ErrBadUsername), errors.Is(err, wa.ErrUsernameNotFound), errors.Is(err, wa.ErrUsernameKey):
		return http.StatusBadRequest
	case errors.Is(err, wa.ErrNotConnected):
		return http.StatusConflict
	}
	return http.StatusBadGateway
}

func (a *API) checkNumber(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Phone string `json:"phone"`
	}
	if !decode(w, r, &in) {
		return
	}
	j, err := a.d.WA.CheckNumber(r.Context(), in.Phone)
	if err != nil {
		writeErr(w, waErrStatus(err), err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"jid": a.memberJID(r.Context(), j), "pn": phoneOf(j), "name": a.d.WA.ContactName(r.Context(), j)})
}

func (a *API) checkUsername(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Username string `json:"username"`
		Key      string `json:"key"`
	}
	if !decode(w, r, &in) {
		return
	}
	j, u, err := a.d.WA.CheckUsername(r.Context(), in.Username, in.Key)
	if err != nil {
		writeErr(w, waErrStatus(err), err.Error())
		return
	}
	name := a.d.WA.ContactName(r.Context(), j)
	if name == "" {
		name = "@" + u
	}
	writeJSON(w, http.StatusOK, map[string]string{"jid": a.memberJID(r.Context(), j), "pn": phoneOf(j), "name": name, "username": u})
}

// memberJID is the JID a contact is stored under. Someone already added by LID keeps that key
// when added again by number, or they would become two chats.
func (a *API) memberJID(ctx context.Context, j types.JID) string {
	if cj, ok := a.d.Gate.Canonical(ctx, j); ok {
		j = cj
	}
	return j.ToNonAD().String() // a LID that is not on the allow-list yet has no canonical form
}

// phoneOf is the phone number of a contact, or "" if it is only known by LID.
func phoneOf(j types.JID) string {
	if j.Server != types.DefaultUserServer {
		return ""
	}
	return "+" + j.User
}

func (a *API) addMember(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id := r.PathValue("id")
	var in struct {
		Kind  string `json:"kind"`
		Phone string `json:"phone"`
		JID   string `json:"jid"`
		Name  string `json:"name"`
		// Username (with its key, if the account asks for one) instead of Phone.
		Username string `json:"username"`
		Key      string `json:"key"`
	}
	if !decode(w, r, &in) {
		return
	}
	if len(in.Name) > 200 {
		writeErr(w, http.StatusBadRequest, "name too long")
		return
	}
	if _, err := a.findProject(ctx, id); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "project not found")
			return
		}
		a.internal(w, err, "find project")
		return
	}
	var m store.Member
	switch in.Kind {
	case "contact":
		var j types.JID
		var username string
		var err error
		if in.Username != "" {
			j, username, err = a.d.WA.CheckUsername(ctx, in.Username, in.Key)
		} else {
			j, err = a.d.WA.CheckNumber(ctx, in.Phone)
		}
		if err != nil {
			writeErr(w, waErrStatus(err), err.Error())
			return
		}
		m = store.Member{Kind: "contact", JID: a.memberJID(ctx, j), PN: phoneOf(j), Username: username, DisplayName: strings.TrimSpace(in.Name)}
	case "group":
		gj, err := types.ParseJID(strings.TrimSpace(in.JID))
		if err != nil || gj.Server != types.GroupServer {
			writeErr(w, http.StatusBadRequest, "jid must be a group JID")
			return
		}
		gs, err := a.d.WA.Groups(ctx)
		if err != nil {
			writeErr(w, waErrStatus(err), err.Error())
			return
		}
		found := false
		for _, g := range gs {
			if g.JID == gj.ToNonAD().String() {
				found = true
				m = store.Member{Kind: "group", JID: g.JID, DisplayName: g.Name}
				if n := strings.TrimSpace(in.Name); n != "" {
					m.DisplayName = n
				}
				break
			}
		}
		if !found {
			writeErr(w, http.StatusBadRequest, "not a member of that group")
			return
		}
	default:
		writeErr(w, http.StatusBadRequest, `kind must be "contact" or "group"`)
		return
	}
	if err := a.d.Store.AddMember(ctx, id, m); err != nil {
		a.internal(w, err, "add member")
		return
	}
	reloadErr := a.membershipChanged(ctx, id)
	a.audit(ctx, "member.add", m.JID, "ok", "project="+id+" kind="+m.Kind)
	if reloadErr != nil {
		a.internal(w, reloadErr, "gate reload")
		return
	}
	writeJSON(w, http.StatusCreated, memberJSON{Kind: m.Kind, JID: m.JID, PN: m.PN, DisplayName: m.DisplayName, Username: m.Username, AddedAt: time.Now()})
}

func (a *API) removeMember(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, jid := r.PathValue("id"), r.PathValue("jid")
	ms, err := a.d.Store.ListMembers(ctx, id)
	if err != nil {
		a.internal(w, err, "list members")
		return
	}
	found := false
	for _, m := range ms {
		found = found || m.JID == jid
	}
	if !found {
		writeErr(w, http.StatusNotFound, "member not found")
		return
	}
	orphaned, err := a.d.Store.RemoveMember(ctx, id, jid)
	if err != nil && !orphaned {
		a.internal(w, err, "remove member")
		return
	}
	reloadErr := a.membershipChanged(ctx, id)
	if orphaned {
		// A message may have been saved between RemoveMember and the reload, while the old
		// index still allowed the chat: purge again now that the gate no longer does.
		if _, perr := a.d.Store.PurgeOrphanedChat(ctx, jid); perr != nil && err == nil {
			err = perr
		}
	}
	detail := fmt.Sprintf("project=%s orphaned_deleted=%t", id, orphaned)
	if err != nil { // rows deleted, some messages or media files could not be removed
		a.d.Log.Warn().Err(err).Msg("control: message cleanup incomplete")
		detail += " media_cleanup=incomplete"
	}
	a.audit(ctx, "member.remove", jid, "ok", detail)
	if reloadErr != nil {
		a.internal(w, reloadErr, "gate reload")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"orphaned_deleted": orphaned})
}

func (a *API) groups(w http.ResponseWriter, r *http.Request) {
	gs, err := a.d.WA.Groups(r.Context())
	if err != nil {
		writeErr(w, waErrStatus(err), err.Error())
		return
	}
	if gs == nil {
		gs = []wa.GroupInfo{}
	}
	writeJSON(w, http.StatusOK, gs)
}

// ---------------------------------------------------------------------------
// agents

type agentJSON struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	CanWrite   bool       `json:"can_write"`
	CreatedAt  time.Time  `json:"created_at"`
	RevokedAt  *time.Time `json:"revoked_at"`
	ProjectIDs []string   `json:"project_ids"`
	// Auth is how the agent was connected: manual (token shown once), oauth or device.
	Auth string `json:"auth"`
	// Client is the name the client reported when it asked to connect (untrusted text).
	Client string `json:"client"`
	// ExpiresAt is when access ends (null = no limit). A revoked agent whose revoked_at is not
	// before expires_at ran out of time.
	ExpiresAt *time.Time `json:"expires_at"`
}

func toAgentJSON(ag store.Agent) agentJSON {
	pids := ag.ProjectIDs
	if pids == nil {
		pids = []string{}
	}
	auth := ag.Auth
	if auth == store.AuthToken {
		auth = "manual"
	}
	return agentJSON{ag.ID, ag.Name, ag.CanWrite, ag.CreatedAt, ag.RevokedAt, pids, auth, ag.Client, ag.ExpiresAt}
}

func (a *API) listAgents(w http.ResponseWriter, r *http.Request) {
	as, err := a.d.Store.ListAgents(r.Context())
	if err != nil {
		a.internal(w, err, "list agents")
		return
	}
	out := make([]agentJSON, 0, len(as))
	for _, ag := range as {
		out = append(out, toAgentJSON(ag))
	}
	writeJSON(w, http.StatusOK, out)
}

func (a *API) createAgent(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var in struct {
		Name       string     `json:"name"`
		ProjectIDs []string   `json:"project_ids"`
		CanWrite   bool       `json:"can_write"`
		ExpiresAt  *time.Time `json:"expires_at"`
	}
	if !decode(w, r, &in) || !a.validExpiry(w, in.ExpiresAt) {
		return
	}
	name, pids, ok := a.validateGrant(w, r, in.Name, in.ProjectIDs)
	if !ok {
		return
	}
	in.Name, in.ProjectIDs = name, pids
	ag, tok, err := a.d.Store.CreateAgent(ctx, in.Name, in.CanWrite, in.ProjectIDs)
	if err != nil {
		a.internal(w, err, "create agent")
		return
	}
	if err := a.limitAgent(ctx, &ag, in.ExpiresAt); err != nil {
		a.internal(w, err, "set agent expiry")
		return
	}
	a.audit(ctx, "agent.create", ag.ID, "ok", fmt.Sprintf("name=%s can_write=%t projects=%s expires_at=%s", ag.Name, ag.CanWrite, strings.Join(ag.ProjectIDs, ","), expiryText(ag.ExpiresAt)))
	// The plain token is returned here and only here; the DB keeps its SHA-256.
	writeJSON(w, http.StatusCreated, map[string]any{"agent": toAgentJSON(ag), "token": tok})
}

// reservedActors are audit actors (and the labels the UI shows for them, en and tr) an
// agent must not be named: the audit log records agents by name, so an agent called e.g.
// "kullanıcı" would pass its actions off as the owner's.
var reservedActors = []string{UserActor, "anonymous", "pigeonhole", "system", "you", "siz",
	"unknown client", "bilinmeyen istemci"}

// reservedName reports whether name, compared case-insensitively with whitespace collapsed,
// is a reserved audit actor or uses the "extension:" actor prefix.
func reservedName(name string) bool {
	n := foldName(name)
	if strings.HasPrefix(n, "extension:") {
		return true
	}
	for _, r := range reservedActors {
		if n == foldName(r) {
			return true
		}
	}
	return false
}

// foldName lowercases with whitespace collapsed and Turkish dotted/dotless i folded to "i",
// so "KULLANICI" matches "kullanıcı".
func foldName(s string) string {
	s = strings.ToLower(strings.Join(strings.Fields(s), " "))
	return strings.NewReplacer("ı", "i", "i̇", "i").Replace(s)
}

// validateGrant checks an agent name (1-64 chars, not a reserved audit actor) and a
// non-empty set of active projects, writing a 400 on failure. It returns the trimmed name
// and the de-duplicated project ids.
func (a *API) validateGrant(w http.ResponseWriter, r *http.Request, name string, projectIDs []string) (string, []string, bool) {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 64 {
		writeErr(w, http.StatusBadRequest, "name (1-64 chars) required")
		return "", nil, false
	}
	if reservedName(name) {
		writeErr(w, http.StatusBadRequest, "name is reserved; choose another agent name")
		return "", nil, false
	}
	pids, ok := a.validateProjects(w, r, projectIDs)
	if !ok {
		return "", nil, false
	}
	return name, pids, true
}

// validateProjects checks a non-empty set of active projects, writing a 400 on failure. It
// returns the de-duplicated project ids in request order.
func (a *API) validateProjects(w http.ResponseWriter, r *http.Request, projectIDs []string) ([]string, bool) {
	seen := map[string]bool{}
	pids := projectIDs[:0:0]
	for _, p := range projectIDs {
		if !seen[p] {
			seen[p] = true
			pids = append(pids, p)
		}
	}
	if len(pids) == 0 {
		writeErr(w, http.StatusBadRequest, "at least one project required")
		return nil, false
	}
	active, err := a.d.Store.ListProjects(r.Context(), false)
	if err != nil {
		a.internal(w, err, "list projects")
		return nil, false
	}
	ok := map[string]bool{}
	for _, p := range active {
		ok[p.ID] = true
	}
	for _, p := range pids {
		if !ok[p] {
			writeErr(w, http.StatusBadRequest, "unknown or archived project: "+p)
			return nil, false
		}
	}
	return pids, true
}

// setAgentProjects is PUT /api/agents/{id}/projects {"project_ids": [...]}: replace an active
// agent's projects. Takes effect at once: the agent's next call sees the new set, and its
// monitors on projects it lost are closed (their waiters are told access was revoked).
func (a *API) setAgentProjects(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var in struct {
		ProjectIDs []string `json:"project_ids"`
	}
	if !decode(w, r, &in) {
		return
	}
	pids, ok := a.validateProjects(w, r, in.ProjectIDs)
	if !ok {
		return
	}
	id := r.PathValue("id")
	old, err := a.d.Store.SetAgentProjects(ctx, id, pids)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "agent not found or no longer active")
			return
		}
		a.internal(w, err, "set agent projects")
		return
	}
	a.d.Hub.CloseAgentExcept(id, pids)
	ag, err := a.d.Store.AgentByID(ctx, id)
	if errors.Is(err, store.ErrRevoked) { // revoked meanwhile
		writeErr(w, http.StatusNotFound, "agent not found or no longer active")
		return
	}
	if err != nil {
		a.internal(w, err, "load agent")
		return
	}
	if !slices.Equal(old, ag.ProjectIDs) {
		a.audit(ctx, "agent.projects", id, "ok", "old="+strings.Join(old, ",")+" new="+strings.Join(ag.ProjectIDs, ","))
		a.bus.pub(sseMsg{"agents", map[string]string{"changed": id}})
	}
	writeJSON(w, http.StatusOK, toAgentJSON(ag))
}

// ---------------------------------------------------------------------------
// connect requests (OAuth / device flow approvals)

func connectMsg(v []oauth.View) sseMsg {
	if v == nil {
		v = []oauth.View{}
	}
	return sseMsg{"connect_requests", map[string]any{"requests": v}}
}

// connectKey identifies a pending list by its request ids (in order).
func connectKey(v []oauth.View) string {
	ids := make([]string, len(v))
	for i, r := range v {
		ids[i] = r.ID
	}
	return strings.Join(ids, ",")
}

func (a *API) pendingConnect() []oauth.View {
	if a.d.Connect == nil {
		return []oauth.View{}
	}
	return a.d.Connect.Pending()
}

func (a *API) listConnect(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, a.pendingConnect())
}

func connectErr(w http.ResponseWriter, err error) bool {
	switch {
	case errors.Is(err, oauth.ErrNotFound):
		writeErr(w, http.StatusNotFound, "connection request not found")
	case errors.Is(err, oauth.ErrNotPending):
		writeErr(w, http.StatusConflict, "connection request is no longer pending")
	default:
		return false
	}
	return true
}

func (a *API) approveConnect(w http.ResponseWriter, r *http.Request) {
	if a.d.Connect == nil {
		writeErr(w, http.StatusNotFound, "connection request not found")
		return
	}
	var in struct {
		Name       string     `json:"name"`
		ProjectIDs []string   `json:"project_ids"`
		CanWrite   bool       `json:"can_write"`
		ExpiresAt  *time.Time `json:"expires_at"`
	}
	if !decode(w, r, &in) || !a.validExpiry(w, in.ExpiresAt) {
		return
	}
	name, pids, ok := a.validateGrant(w, r, in.Name, in.ProjectIDs)
	if !ok {
		return
	}
	id := r.PathValue("id")
	client := a.d.Connect.ClientName(id)
	ag, err := a.d.Connect.Approve(r.Context(), id, name, in.CanWrite, pids)
	if err != nil {
		if !connectErr(w, err) {
			a.internal(w, err, "approve connection")
		}
		return
	}
	// The limit is checked on every use of the agent's tokens, so it applies even to a device
	// client that polled in between.
	if err := a.limitAgent(r.Context(), &ag, in.ExpiresAt); err != nil {
		a.internal(w, err, "set agent expiry")
		return
	}
	a.audit(r.Context(), "connect.approve", ag.ID, "ok", fmt.Sprintf("request=%s client=%q name=%s can_write=%t projects=%s expires_at=%s", id, client, ag.Name, ag.CanWrite, strings.Join(ag.ProjectIDs, ","), expiryText(ag.ExpiresAt)))
	writeJSON(w, http.StatusOK, map[string]any{"agent": toAgentJSON(ag)})
}

func (a *API) denyConnect(w http.ResponseWriter, r *http.Request) {
	if a.d.Connect == nil {
		writeErr(w, http.StatusNotFound, "connection request not found")
		return
	}
	id := r.PathValue("id")
	client := a.d.Connect.ClientName(id)
	if err := a.d.Connect.Deny(id); err != nil {
		if !connectErr(w, err) {
			a.internal(w, err, "deny connection")
		}
		return
	}
	a.audit(r.Context(), "connect.deny", id, "ok", fmt.Sprintf("client=%q", client))
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (a *API) revokeAgent(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := a.d.Store.RevokeAgent(r.Context(), id); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "agent not found")
			return
		}
		a.internal(w, err, "revoke agent")
		return
	}
	a.d.Hub.CloseAgent(id)
	a.audit(r.Context(), "agent.revoke", id, "ok", "")
	a.dropAgentSends(r.Context(), id, "agent revoked")
	a.bus.pub(sseMsg{"agents", map[string]string{"changed": id}})
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// ---------------------------------------------------------------------------
// audit, monitors

type auditEntryJSON struct {
	ID     int64     `json:"id"`
	TS     time.Time `json:"ts"`
	Actor  string    `json:"actor"`
	Action string    `json:"action"`
	Target string    `json:"target"`
	Result string    `json:"result"`
	Detail string    `json:"detail"`
}

func auditJSON(e store.Entry) auditEntryJSON { return auditEntryJSON(e) }

func (a *API) listAudit(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := store.AuditFilter{Actor: q.Get("actor"), Action: q.Get("action"), Target: q.Get("target")}
	if s := q.Get("limit"); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil || n < 1 {
			writeErr(w, http.StatusBadRequest, "limit must be a positive integer")
			return
		}
		f.Limit = n
	}
	if s := q.Get("before"); s != "" {
		if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
			f.Before = t
		} else if n, err := strconv.ParseInt(s, 10, 64); err == nil {
			f.Before = time.UnixMilli(n)
		} else {
			writeErr(w, http.StatusBadRequest, "before must be RFC 3339 or unix milliseconds")
			return
		}
	}
	es, err := a.d.Store.ListAudit(r.Context(), f)
	if err != nil {
		a.internal(w, err, "list audit")
		return
	}
	out := make([]auditEntryJSON, 0, len(es))
	for _, e := range es {
		out = append(out, auditJSON(e))
	}
	writeJSON(w, http.StatusOK, out)
}

type monitorJSON struct {
	ID         string    `json:"id"`
	AgentID    string    `json:"agent_id"`
	ProjectID  string    `json:"project_id"`
	OpenedAt   time.Time `json:"opened_at"`
	LastActive time.Time `json:"last_active"`
	Buffered   int       `json:"buffered"`
}

func (a *API) monitors(w http.ResponseWriter, r *http.Request) {
	act := a.d.Hub.Active()
	out := make([]monitorJSON, 0, len(act))
	for _, m := range act {
		out = append(out, monitorJSON(m))
	}
	writeJSON(w, http.StatusOK, out)
}

// limitsUsage reports how full each send window is (read-only; for the menu-bar panel).
func (a *API) limitsUsage(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, a.d.Limiter.Usage())
}

// ---------------------------------------------------------------------------
// settings

type intSetting struct {
	key      string
	def      int
	min, max int
}

// LimitKeys are the limiter settings; each is clamped to [1, 2×default] so limits can be
// tuned but never effectively disabled.
var LimitKeys = func() []intSetting {
	d := limits.DefaultConfig()
	mk := func(k string, def int) intSetting { return intSetting{k, def, 1, 2 * def} }
	return []intSetting{
		mk("limits_agent_per_min", d.AgentPerMin),
		mk("limits_agent_per_hour", d.AgentPerHour),
		mk("limits_chat_per_hour", d.ChatPerHour),
		mk("limits_account_per_day", d.AccountPerDay),
	}
}()

var retentionKeys = []intSetting{
	{"retention_messages_days", 30, 1, 365},
	{"retention_audit_days", 90, 7, 365},
}

func allSettings() []intSetting {
	return append(append([]intSetting(nil), LimitKeys...), retentionKeys...)
}

func clamp(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func readInt(ctx context.Context, db *store.DB, s intSetting) int {
	v, ok, err := db.GetSetting(ctx, s.key)
	if err != nil || !ok {
		return s.def
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return s.def
	}
	return clamp(n, s.min, s.max)
}

// LoadLimits reads the limiter caps from settings (missing/invalid = default, clamped).
func LoadLimits(ctx context.Context, db *store.DB) limits.Config {
	v := make([]int, len(LimitKeys))
	for i, s := range LimitKeys {
		v[i] = readInt(ctx, db, s)
	}
	return limits.Config{AgentPerMin: v[0], AgentPerHour: v[1], ChatPerHour: v[2], AccountPerDay: v[3]}
}

// enumSetting is a string setting restricted to a fixed set of values; the first is the default.
type enumSetting struct {
	key    string
	values []string
}

// UIKeys are the desktop UI preferences. The tray reads ui_locale too.
var UIKeys = []enumSetting{
	{"ui_locale", []string{"system", "en", "tr"}},
	{"ui_theme", []string{"system", "light", "dark"}},
}

func (s enumSetting) valid(v string) bool {
	for _, x := range s.values {
		if x == v {
			return true
		}
	}
	return false
}

func readEnum(ctx context.Context, db *store.DB, s enumSetting) string {
	v, ok, err := db.GetSetting(ctx, s.key)
	if err != nil || !ok || !s.valid(v) {
		return s.values[0]
	}
	return v
}

// boolSetting is an on/off setting stored as "1"/"0" (missing or other = def).
type boolSetting struct {
	key string
	def bool
}

// KillBlocksReadingKey: while the kill switch is on, agents may not read either (every tool
// but hello is refused, monitors get no events). Off by default: the kill switch then stops
// only outbound actions.
const KillBlocksReadingKey = "kill_blocks_reading"

// SystemNotificationsKey: the app posts system notifications (connection requests, keyword
// alerts, the end-of-day summary). Off by default; the owner opts in under Settings.
const SystemNotificationsKey = "system_notifications"

// BoolKeys are the on/off settings.
var BoolKeys = []boolSetting{{KillBlocksReadingKey, false}, {SystemNotificationsKey, false}}

// ReadBool reads an on/off setting; an unreadable setting gives fail-closed true for
// KillBlocksReadingKey and def otherwise, with the error.
func ReadBool(ctx context.Context, db *store.DB, key string, def bool) (bool, error) {
	v, ok, err := db.GetSetting(ctx, key)
	if err != nil {
		return key == KillBlocksReadingKey || def, err
	}
	if !ok {
		return def, nil
	}
	switch v {
	case "1":
		return true, nil
	case "0":
		return false, nil
	}
	return def, nil
}

func (a *API) settingsMap(ctx context.Context) map[string]any {
	out := map[string]any{}
	for _, s := range BoolKeys {
		out[s.key], _ = ReadBool(ctx, a.d.Store, s.key, s.def)
	}
	for _, s := range allSettings() {
		out[s.key] = readInt(ctx, a.d.Store, s)
	}
	for _, s := range UIKeys {
		out[s.key] = readEnum(ctx, a.d.Store, s)
	}
	return out
}

func (a *API) getSettings(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, a.settingsMap(r.Context()))
}

func (a *API) putSettings(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var in map[string]json.RawMessage
	if !decode(w, r, &in) {
		return
	}
	if len(in) == 0 {
		writeErr(w, http.StatusBadRequest, "no settings given")
		return
	}
	known := map[string]intSetting{}
	for _, s := range allSettings() {
		known[s.key] = s
	}
	enums := map[string]enumSetting{}
	for _, s := range UIKeys {
		enums[s.key] = s
	}
	bools := map[string]bool{}
	for _, s := range BoolKeys {
		bools[s.key] = true
	}
	vals := map[string]string{}
	for k, raw := range in { // validate everything before writing anything
		if bools[k] {
			var b bool
			if err := json.Unmarshal(raw, &b); err != nil {
				writeErr(w, http.StatusBadRequest, "setting "+k+" must be true or false")
				return
			}
			vals[k] = "0"
			if b {
				vals[k] = "1"
			}
			continue
		}
		if s, ok := enums[k]; ok {
			var v string
			if err := json.Unmarshal(raw, &v); err != nil || !s.valid(v) {
				writeErr(w, http.StatusBadRequest, "setting "+k+" must be one of: "+strings.Join(s.values, ", "))
				return
			}
			vals[k] = v
			continue
		}
		s, ok := known[k]
		if !ok {
			writeErr(w, http.StatusBadRequest, "unknown or read-only setting: "+k)
			return
		}
		var n int
		if err := json.Unmarshal(raw, &n); err != nil {
			writeErr(w, http.StatusBadRequest, "setting "+k+" must be an integer")
			return
		}
		vals[k] = strconv.Itoa(clamp(n, s.min, s.max))
	}
	keys := make([]string, 0, len(vals))
	for k := range vals {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var parts []string
	for _, k := range keys {
		if err := a.d.Store.SetSetting(ctx, k, vals[k]); err != nil {
			a.internal(w, err, "save settings")
			return
		}
		parts = append(parts, k+"="+vals[k])
	}
	a.d.Limiter.SetConfig(LoadLimits(ctx, a.d.Store))
	if v, ok := vals[KillBlocksReadingKey]; ok {
		a.d.Limiter.SetBlockReads(v == "1")
	}
	a.audit(ctx, "settings.update", "", "ok", strings.Join(parts, " "))
	out := a.settingsMap(ctx)
	a.bus.pub(sseMsg{"settings", out})
	writeJSON(w, http.StatusOK, out)
}

// ---------------------------------------------------------------------------
// SSE

type sseMsg struct {
	event string
	data  any
}

type bus struct {
	mu     sync.Mutex
	subs   map[chan sseMsg]struct{}
	closed bool
}

func newBus() *bus { return &bus{subs: map[chan sseMsg]struct{}{}} }

// sub returns a subscription channel (closed when the bus closes) and an unsubscribe func.
func (b *bus) sub() (chan sseMsg, func()) {
	ch := make(chan sseMsg, 64)
	b.mu.Lock()
	if b.closed {
		close(ch)
	} else {
		b.subs[ch] = struct{}{}
	}
	b.mu.Unlock()
	return ch, func() {
		b.mu.Lock()
		if _, ok := b.subs[ch]; ok {
			delete(b.subs, ch)
			close(ch)
		}
		b.mu.Unlock()
	}
}

// pub never blocks: a slow subscriber misses messages.
func (b *bus) pub(m sseMsg) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for ch := range b.subs {
		select {
		case ch <- m:
		default:
		}
	}
}

func (b *bus) close() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.closed = true
	for ch := range b.subs {
		close(ch)
		delete(b.subs, ch)
	}
}

type sseWriter struct {
	w http.ResponseWriter
	f http.Flusher
}

func startSSE(w http.ResponseWriter) (*sseWriter, bool) {
	f, ok := w.(http.Flusher)
	if !ok {
		writeErr(w, http.StatusInternalServerError, "streaming unsupported")
		return nil, false
	}
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	f.Flush()
	return &sseWriter{w, f}, true
}

func (s *sseWriter) send(m sseMsg) error {
	b, err := json.Marshal(m.data)
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintf(s.w, "event: %s\ndata: %s\n\n", m.event, b); err != nil {
		return err
	}
	s.f.Flush()
	return nil
}

func (s *sseWriter) comment(c string) error {
	if _, err := fmt.Fprintf(s.w, ": %s\n\n", c); err != nil {
		return err
	}
	s.f.Flush()
	return nil
}

func stateMsg(s wa.State) sseMsg { return sseMsg{"state", map[string]string{"state": s.String()}} }

// qr streams pairing QR codes (`qr` {code}) and state changes (`state` {state}); it ends once
// the connection is established.
func (a *API) qr(w http.ResponseWriter, r *http.Request) {
	ch, unsub := a.qrb.sub()
	defer unsub()
	sw, ok := startSSE(w)
	if !ok {
		return
	}
	st := a.d.WA.State()
	if sw.send(stateMsg(st)) != nil || st == wa.Connected {
		return
	}
	a.mu.Lock()
	code := a.lastQR
	a.mu.Unlock()
	if code != "" && st == wa.WaitingQR {
		if sw.send(sseMsg{"qr", map[string]string{"code": code}}) != nil {
			return
		}
	}
	hb := time.NewTicker(a.d.Heartbeat)
	defer hb.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-hb.C:
			if sw.comment("heartbeat") != nil {
				return
			}
		case m, ok := <-ch:
			if !ok || sw.send(m) != nil {
				return
			}
			if m.event == "state" {
				if s, _ := m.data.(map[string]string); s["state"] == wa.Connected.String() {
					return
				}
			}
		}
	}
}

// events streams `state`, `audit` (new entries), `monitors` {count}, `connect_requests`
// {requests} (pending agent connections, sent on connect and on every change) and `settings`
// (the full settings object after each change) events plus a heartbeat comment, for the tray and the UI.
func (a *API) events(w http.ResponseWriter, r *http.Request) {
	ch, unsub := a.bus.sub()
	defer unsub()
	sw, ok := startSSE(w)
	if !ok {
		return
	}
	count := len(a.d.Hub.Active())
	// What this client was last sent. bus.pub never blocks, so a lagging subscriber can miss a
	// message; the poll below re-sends the WhatsApp state and the pending connection requests
	// when they differ, so the tray never keeps a stale list (and a stuck attention dot).
	st0, pending := a.d.WA.State(), a.pendingConnect()
	sentState, sentConnect := st0.String(), connectKey(pending)
	if sw.send(stateMsg(st0)) != nil || sw.send(sseMsg{"monitors", map[string]int{"count": count}}) != nil ||
		sw.send(connectMsg(pending)) != nil {
		return
	}
	hb := time.NewTicker(a.d.Heartbeat)
	defer hb.Stop()
	mp := time.NewTicker(a.d.MonitorPoll)
	defer mp.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-hb.C:
			if sw.comment("heartbeat") != nil {
				return
			}
		case <-mp.C:
			if n := len(a.d.Hub.Active()); n != count {
				count = n
				if sw.send(sseMsg{"monitors", map[string]int{"count": n}}) != nil {
					return
				}
			}
			if st := a.d.WA.State(); st.String() != sentState {
				sentState = st.String()
				if sw.send(stateMsg(st)) != nil {
					return
				}
			}
			if p := a.pendingConnect(); connectKey(p) != sentConnect {
				sentConnect = connectKey(p)
				if sw.send(connectMsg(p)) != nil {
					return
				}
			}
		case m, ok := <-ch:
			if !ok || sw.send(m) != nil {
				return
			}
			switch d := m.data.(type) {
			case map[string]string:
				if m.event == "state" {
					sentState = d["state"]
				}
			case map[string]any:
				if v, ok := d["requests"].([]oauth.View); ok && m.event == "connect_requests" {
					sentConnect = connectKey(v)
				}
			}
		}
	}
}
