// Package oauth connects agents by approval instead of copied tokens. It is a small OAuth 2.1
// authorization server for MCP clients on the loopback MCP listener: protected-resource and
// authorization-server metadata (RFC 9728, RFC 8414), dynamic client registration (RFC 7591),
// the authorization code grant with mandatory PKCE S256, rotating refresh tokens and the
// device authorization grant (RFC 8628) for the stdio bridge.
//
// Every authorization is a pending request that only the owner can approve or deny, through
// the control API (Broker.Approve / Broker.Deny). Nothing on the MCP listener can approve.
package oauth

import (
	"net/http"

	"github.com/furkanmeclis/pigeonhole/sidecar/internal/peerproc"

	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/rs/zerolog"

	"github.com/furkanmeclis/pigeonhole/sidecar/internal/store"
)

// Limits and lifetimes.
const (
	// PendingTTL is how long a request waits for the owner.
	PendingTTL = 10 * time.Minute
	// CodeTTL is how long an authorization code is valid after approval.
	CodeTTL = 60 * time.Second
	// AccessTTL is the lifetime of an access token.
	AccessTTL = time.Hour
	// RefreshTTL is the lifetime of a refresh token; each use replaces it with a new one.
	RefreshTTL = 90 * 24 * time.Hour
	// MaxPending caps open requests so a local process cannot flood the owner.
	MaxPending = 5
	// RegistrationsPerMinute caps dynamic client registrations.
	RegistrationsPerMinute = 10
	// DeviceInterval is the polling interval told to device-flow clients.
	DeviceInterval = 2 * time.Second
	// keepDecided is how long a decided or expired request stays answerable to status polls.
	keepDecided = 10 * time.Minute
	// MaxClientName is the longest client name kept (runes).
	MaxClientName = 64
)

// Request kinds.
const (
	KindOAuth  = "oauth"  // authorization code flow (browser page)
	KindDevice = "device" // device flow (stdio bridge)
)

// Request statuses.
const (
	StatusPending  = "pending"
	StatusApproved = "approved"
	StatusDenied   = "denied"
	StatusExpired  = "expired"
)

// Errors returned by Approve and Deny.
var (
	ErrNotFound   = errors.New("oauth: no such request")
	ErrNotPending = errors.New("oauth: request is no longer pending")
	ErrTooMany    = errors.New("oauth: too many pending requests")
)

// AuditActor is the actor recorded for steps taken by a not yet approved client.
const AuditActor = "anonymous"

type request struct {
	id         string
	kind       string
	clientID   string
	clientName string
	match      string // short code shown on the page/terminal and in the app
	created    time.Time
	expires    time.Time
	status     string
	decided    time.Time

	// authorization code flow
	redirectURI string
	state       string
	challenge   string

	// set on approval
	agent       store.Agent
	authCode    string
	codeExpires time.Time // approval + CodeTTL: credentials must be claimed by then (both kinds)
	codeUsed    bool
	// claimed: tokens were issued for this approval. discarded: they never will be (failed
	// redemption or CodeTTL passed) and the agent was revoked.
	claimed, discarded bool

	// device flow
	deviceHash string
	lastPoll   time.Time

	// process: the local process that asked (device) or registered the client (oauth);
	// nil if unknown. Untrusted display information only.
	process *peerproc.Info
	// statusKey: the authorize page's cookie secret; status polling requires it.
	statusKey string
}

// View is a pending request as shown to the owner.
type View struct {
	ID         string    `json:"id"`
	Kind       string    `json:"kind"`
	ClientName string    `json:"client_name"`
	Code       string    `json:"code"`
	CreatedAt  time.Time `json:"created_at"`
	ExpiresAt  time.Time `json:"expires_at"`
	// Process is the local program behind the request (null if unknown). Display only.
	Process *peerproc.Info `json:"process"`
}

// Deps are the broker's collaborators.
type Deps struct {
	Store *store.DB
	Log   zerolog.Logger
	// Clock defaults to time.Now.
	Clock func() time.Time
	// Identify names the local process behind a request (display only). Defaults to
	// peerproc.FromRequest.
	Identify func(*http.Request) (peerproc.Info, error)
	// DeviceInterval is the device-flow polling interval. Defaults to DeviceInterval.
	DeviceInterval time.Duration
}

// Broker holds pending requests (in memory: they never outlive the process) and issues
// tokens. Use New.
type Broker struct {
	d Deps

	mu       sync.Mutex
	reqs     map[string]*request
	codes    map[string]*request // authorization code -> request
	devices  map[string]*request // sha256(device_code) -> request
	regTimes []time.Time
	devTimes []time.Time
	// clientProc: the process that registered each client (display only, bounded).
	clientProc map[string]peerproc.Info
	onChange   []func([]View)
}

// maxClientProc bounds clientProc; registrations are rate limited anyway.
const maxClientProc = 256

// New builds a broker.
func New(d Deps) *Broker {
	if d.Clock == nil {
		d.Clock = time.Now
	}
	if d.Identify == nil {
		d.Identify = peerproc.FromRequest
	}
	if d.DeviceInterval <= 0 {
		d.DeviceInterval = DeviceInterval
	}
	return &Broker{d: d, reqs: map[string]*request{}, codes: map[string]*request{}, devices: map[string]*request{}, clientProc: map[string]peerproc.Info{}}
}

// OnChange registers fn, called (outside any lock) with the pending list whenever it changes.
func (b *Broker) OnChange(fn func([]View)) {
	b.mu.Lock()
	b.onChange = append(b.onChange, fn)
	b.mu.Unlock()
}

func (b *Broker) changed() {
	b.mu.Lock()
	fns := append([]func([]View){}, b.onChange...)
	v := b.pendingLocked()
	b.mu.Unlock()
	for _, fn := range fns {
		fn(v)
	}
}

func (b *Broker) audit(e store.Entry) {
	if err := b.d.Store.Audit(context.Background(), e); err != nil {
		b.d.Log.Error().Err(err).Str("action", e.Action).Msg("oauth: audit failed")
	}
}

// Pending lists the open requests, oldest first (expired ones are swept first).
func (b *Broker) Pending() []View {
	b.Sweep()
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.pendingLocked()
}

func (b *Broker) pendingLocked() []View {
	out := []View{}
	for _, r := range b.reqs {
		if r.status == StatusPending {
			out = append(out, View{ID: r.id, Kind: r.kind, ClientName: r.clientName, Code: r.match, CreatedAt: r.created, ExpiresAt: r.expires, Process: r.process})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.Before(out[j].CreatedAt)
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// Sweep expires overdue requests and forgets old decided ones. Run it periodically (Run).
func (b *Broker) Sweep() {
	now := b.d.Clock()
	var expired, unclaimed []*request
	b.mu.Lock()
	for id, r := range b.reqs {
		if r.status == StatusApproved && !r.claimed && !r.discarded && !now.Before(r.codeExpires) {
			r.discarded = true
			unclaimed = append(unclaimed, r)
		}
		switch {
		case r.status == StatusPending && !now.Before(r.expires):
			r.status, r.decided = StatusExpired, now
			expired = append(expired, r)
		case r.status != StatusPending && now.Sub(r.decided) >= keepDecided:
			b.dropLocked(id, r)
		}
		if r.authCode != "" && !r.codeUsed && !now.Before(r.codeExpires) {
			delete(b.codes, r.authCode)
		}
	}
	b.mu.Unlock()
	for _, r := range expired {
		b.audit(store.Entry{Actor: AuditActor, Action: "connect.expire", Target: r.id, Result: "expired", Detail: clientDetail(r)})
	}
	for _, r := range unclaimed {
		b.revokeUnclaimed(r, "approved but never claimed")
	}
	if len(expired) > 0 {
		b.changed()
	}
}

// revokeUnclaimed revokes the agent of an approval whose credentials will never be issued, so
// no live agent without a client is left behind. The caller has set r.discarded.
func (b *Broker) revokeUnclaimed(r *request, why string) {
	if err := b.d.Store.RevokeAgent(context.Background(), r.agent.ID); err != nil && !errors.Is(err, store.ErrNotFound) {
		b.d.Log.Error().Err(err).Msg("oauth: revoke unclaimed agent")
	}
	b.audit(store.Entry{Actor: AuditActor, Action: "connect.expire", Target: r.agent.ID, Result: "expired", Detail: why + "; " + clientDetail(r)})
}

// discard marks r as never to be claimed and revokes its agent (once).
func (b *Broker) discard(r *request, why string) {
	b.mu.Lock()
	first := !r.discarded && !r.claimed
	r.discarded = true
	b.mu.Unlock()
	if first {
		b.revokeUnclaimed(r, why)
	}
}

// claim marks r's credentials as issued; false if it was discarded meanwhile.
func (b *Broker) claim(r *request) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if r.discarded {
		return false
	}
	r.claimed = true
	return true
}

func (b *Broker) dropLocked(id string, r *request) {
	delete(b.reqs, id)
	if r.authCode != "" {
		delete(b.codes, r.authCode)
	}
	if r.deviceHash != "" {
		delete(b.devices, r.deviceHash)
	}
}

// Run sweeps every few seconds until ctx is done.
func (b *Broker) Run(ctx context.Context) {
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			b.Sweep()
		}
	}
}

func clientDetail(r *request) string {
	return fmt.Sprintf("client=%q kind=%s", r.clientName, r.kind)
}

// newRequest registers a pending request (ErrTooMany past MaxPending). The caller fills the
// flow-specific fields through fill, under the broker lock.
func (b *Broker) newRequest(kind, clientID, clientName string, fill func(*request)) (*request, error) {
	b.Sweep()
	id, err := randHex(16)
	if err != nil {
		return nil, err
	}
	match, err := matchCode()
	if err != nil {
		return nil, err
	}
	now := b.d.Clock()
	r := &request{id: id, kind: kind, clientID: clientID, clientName: clientName, match: match, created: now, expires: now.Add(PendingTTL), status: StatusPending}
	b.mu.Lock()
	n := 0
	for _, x := range b.reqs {
		if x.status == StatusPending {
			n++
		}
	}
	if n >= MaxPending {
		b.mu.Unlock()
		b.audit(store.Entry{Actor: AuditActor, Action: "connect.request", Result: "denied", Detail: clientDetail(r) + " too many pending requests"})
		return nil, ErrTooMany
	}
	if fill != nil {
		fill(r)
	}
	b.reqs[id] = r
	b.mu.Unlock()
	b.audit(store.Entry{Actor: AuditActor, Action: "connect.request", Target: id, Result: "pending", Detail: clientDetail(r)})
	b.changed()
	return r, nil
}

// Approve creates the agent for request id (name, scopes as chosen by the owner) and lets the
// client finish: an authorization code for the browser flow, tokens on the next device poll.
func (b *Broker) Approve(ctx context.Context, id, name string, canWrite bool, projectIDs []string) (store.Agent, error) {
	b.Sweep()
	b.mu.Lock()
	r, ok := b.reqs[id]
	if !ok {
		b.mu.Unlock()
		return store.Agent{}, ErrNotFound
	}
	if r.status != StatusPending {
		b.mu.Unlock()
		return store.Agent{}, ErrNotPending
	}
	kind, client := r.kind, r.clientName
	b.mu.Unlock()

	auth := store.AuthOAuth
	if kind == KindDevice {
		auth = store.AuthDevice
	}
	ag, err := b.d.Store.CreateLinkedAgent(ctx, name, canWrite, projectIDs, auth, client)
	if err != nil {
		return store.Agent{}, err
	}
	code := ""
	if kind == KindOAuth {
		if code, err = randToken(); err != nil {
			_ = b.d.Store.RevokeAgent(context.WithoutCancel(ctx), ag.ID)
			return store.Agent{}, err
		}
	}
	now := b.d.Clock()
	b.mu.Lock()
	if r.status != StatusPending { // expired or denied while the agent was being created
		b.mu.Unlock()
		_ = b.d.Store.RevokeAgent(context.WithoutCancel(ctx), ag.ID)
		return store.Agent{}, ErrNotPending
	}
	r.status, r.decided, r.agent = StatusApproved, now, ag
	r.codeExpires = now.Add(CodeTTL)
	if code != "" {
		r.authCode = code
		b.codes[code] = r
	}
	b.mu.Unlock()
	b.changed()
	return ag, nil
}

// Deny rejects request id.
func (b *Broker) Deny(id string) error {
	b.Sweep()
	b.mu.Lock()
	r, ok := b.reqs[id]
	if !ok {
		b.mu.Unlock()
		return ErrNotFound
	}
	if r.status != StatusPending {
		b.mu.Unlock()
		return ErrNotPending
	}
	r.status, r.decided = StatusDenied, b.d.Clock()
	b.mu.Unlock()
	b.changed()
	return nil
}

// ClientName returns the reported client name of request id ("" if unknown).
func (b *Broker) ClientName(id string) string {
	b.mu.Lock()
	defer b.mu.Unlock()
	if r, ok := b.reqs[id]; ok {
		return r.clientName
	}
	return ""
}

// ---------------------------------------------------------------------------
// helpers

func randHex(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func randToken() (string, error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b[:]), nil
}

// matchAlphabet has no look-alike characters (0/O, 1/I/L).
const matchAlphabet = "ABCDEFGHJKMNPQRSTUVWXYZ23456789"

// matchCode is a short code such as "K7P-Q2M" that the owner compares between the client's
// page and the app.
func matchCode() (string, error) {
	var raw [6]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	var sb strings.Builder
	for i, c := range raw {
		if i == 3 {
			sb.WriteByte('-')
		}
		sb.WriteByte(matchAlphabet[int(c)%len(matchAlphabet)])
	}
	return sb.String(), nil
}

func sha256Hex(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

// CleanClientName makes a client-reported name safe to show: no control or format characters
// (bidi overrides), collapsed whitespace, at most MaxClientName runes.
func CleanClientName(s string) string {
	if !utf8.ValidString(s) {
		s = strings.ToValidUTF8(s, "")
	}
	var sb strings.Builder
	space := false
	n := 0
	for _, r := range strings.TrimSpace(s) {
		if unicode.IsSpace(r) {
			space = true
			continue
		}
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			continue
		}
		if space && sb.Len() > 0 {
			if n >= MaxClientName {
				break
			}
			sb.WriteByte(' ')
			n++
		}
		space = false
		if n >= MaxClientName {
			break
		}
		sb.WriteRune(r)
		n++
	}
	out := strings.TrimSpace(sb.String())
	if out == "" {
		return "Unknown client"
	}
	return out
}
