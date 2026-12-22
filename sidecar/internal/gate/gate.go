// Package gate is the permission gate: it decides whether a WhatsApp chat is visible to and
// sendable by AI agents. It is fail-closed: anything it cannot positively match against the
// allow-list (unknown LID, unloaded index, resolver error, unsupported server) is denied.
//
// Canonical chat key = jid.ToNonAD().String(), e.g. "905321234567@s.whatsapp.net" or
// "120363...@g.us". LID JIDs ("...@lid") are resolved to their phone-number JID first.
package gate

import (
	"context"
	"errors"
	"sort"
	"sync"
	"time"

	"go.mau.fi/whatsmeow/types"

	"github.com/furkanmeclis/pigeonhole/sidecar/internal/model"
)

// HoldTTL is how long an event from an unresolved LID is kept in memory before being dropped.
const HoldTTL = 10 * time.Minute

// HoldCap bounds the number of held events (memory-DoS guard); the oldest are dropped first.
const HoldCap = 1000

// ErrUnknownLID is returned by a LIDResolver when no LID -> PN mapping is known.
var ErrUnknownLID = errors.New("gate: unknown LID")

// LIDResolver maps a LID JID to its phone-number JID. It returns ErrUnknownLID when unknown.
type LIDResolver interface {
	PNForLID(ctx context.Context, lid types.JID) (types.JID, error)
}

type storeResolver func(ctx context.Context, lid string) (string, bool, error)

func (f storeResolver) PNForLID(ctx context.Context, lid types.JID) (types.JID, error) {
	pn, ok, err := f(ctx, lid.ToNonAD().String())
	if err != nil {
		return types.JID{}, err
	}
	if !ok {
		return types.JID{}, ErrUnknownLID
	}
	return types.ParseJID(pn)
}

// StoreResolver adapts a string lookup such as (*store.DB).PNForLID to a LIDResolver.
func StoreResolver(f func(ctx context.Context, lid string) (string, bool, error)) LIDResolver {
	return storeResolver(f)
}

// Option configures a Gate.
type Option func(*Gate)

// WithClock overrides the clock (tests).
func WithClock(now func() time.Time) Option {
	return func(g *Gate) { g.now = now }
}

type held struct {
	ev  model.Event
	lid types.JID
	at  time.Time
}

// Gate holds the cached membership index and the pending (unresolved-LID) buffer.
// All methods are safe for concurrent use.
type Gate struct {
	load func(ctx context.Context) (map[string][]string, error)
	r    LIDResolver
	now  func() time.Time

	mu  sync.RWMutex
	idx map[string][]string // nil until the first successful Reload: deny everything

	hmu  sync.Mutex
	held []held
}

// New creates a Gate. It does no I/O: call Reload before use; until then everything is denied.
// idx is typically (*store.DB).MembershipIndex (jid -> active project ids).
func New(idx func(ctx context.Context) (map[string][]string, error), r LIDResolver, opts ...Option) *Gate {
	g := &Gate{load: idx, r: r, now: time.Now}
	for _, o := range opts {
		o(g)
	}
	return g
}

// Reload reloads the membership index. On error the index is dropped and everything is
// denied until a later Reload succeeds (fail closed: the stored membership may have changed
// in a way the old index does not reflect, e.g. a removed chat).
func (g *Gate) Reload(ctx context.Context) error {
	if g.load == nil {
		g.clear()
		return errors.New("gate: no membership index source")
	}
	m, err := g.load(ctx)
	if err != nil {
		g.clear()
		return err
	}
	next := make(map[string][]string, len(m))
	for k, v := range m {
		key := k
		if j, err := types.ParseJID(k); err == nil {
			key = j.ToNonAD().String()
		}
		next[key] = append(next[key], v...)
	}
	for k, v := range next {
		next[k] = dedupSorted(v)
	}
	g.mu.Lock()
	g.idx = next
	g.mu.Unlock()
	return nil
}

func (g *Gate) clear() {
	g.mu.Lock()
	g.idx = nil
	g.mu.Unlock()
}

func dedupSorted(v []string) []string {
	out := make([]string, 0, len(v))
	for _, s := range v {
		if s != "" {
			out = append(out, s)
		}
	}
	sort.Strings(out)
	w := 0
	for i, s := range out {
		if i == 0 || s != out[w-1] {
			out[w] = s
			w++
		}
	}
	return out[:w]
}

// Canonical strips device/agent and resolves LID -> PN. It returns false only when the JID is
// a LID that cannot be resolved (unknown, resolver error or no resolver) or resolves to
// something that is not a user JID. Other servers pass through (and are denied by Projects).
func (g *Gate) Canonical(ctx context.Context, jid types.JID) (types.JID, bool) {
	j := jid.ToNonAD()
	if j.Server != types.HiddenUserServer {
		return j, true
	}
	if g.r == nil {
		return types.JID{}, false
	}
	pn, err := g.r.PNForLID(ctx, j)
	if err != nil {
		return types.JID{}, false
	}
	pn = pn.ToNonAD()
	if pn.Server != types.DefaultUserServer || pn.User == "" {
		return types.JID{}, false
	}
	return pn, true
}

// Projects returns the active project ids allowing chat (a copy). Empty = not allowed.
func (g *Gate) Projects(ctx context.Context, chat types.JID) []string {
	c, ok := g.Canonical(ctx, chat)
	if !ok {
		return nil
	}
	return g.projectsCanonical(c)
}

func (g *Gate) projectsCanonical(c types.JID) []string {
	if c.User == "" || (c.Server != types.DefaultUserServer && c.Server != types.GroupServer) {
		return nil
	}
	g.mu.RLock()
	defer g.mu.RUnlock()
	ps := g.idx[c.String()]
	if len(ps) == 0 {
		return nil
	}
	return append([]string(nil), ps...)
}

// CanSend reports whether an agent bound to agentProjects may send to chat: true only if the
// agent's projects intersect the chat's active projects.
func (g *Gate) CanSend(agentProjects []string, chat types.JID) bool {
	if len(agentProjects) == 0 {
		return false
	}
	ps := g.Projects(context.Background(), chat)
	for _, a := range agentProjects {
		for _, p := range ps {
			if a != "" && a == p {
				return true
			}
		}
	}
	return false
}

// Hold buffers an event whose chat is the unresolved LID lid (memory only, never disk).
// The event is bound to its chat: it is buffered only if lid is a LID JID and ev.Chat is that
// same LID (device suffix ignored); otherwise it is dropped. Expired entries are pruned and,
// when HoldCap is exceeded, the oldest held event is dropped.
func (g *Gate) Hold(ev model.Event, lid types.JID) {
	l := lid.ToNonAD()
	if l.Server != types.HiddenUserServer || l.User == "" {
		return
	}
	chat, err := types.ParseJID(ev.Chat)
	if err != nil || chat.ToNonAD() != l {
		return
	}
	now := g.now()
	h := held{ev: ev, lid: l, at: now}
	g.hmu.Lock()
	defer g.hmu.Unlock()
	g.held = append(pruneExpired(g.held, now), h)
	if over := len(g.held) - HoldCap; over > 0 {
		g.held = append([]held(nil), g.held[over:]...)
	}
}

// pruneExpired drops entries at least HoldTTL old (in place).
func pruneExpired(hs []held, now time.Time) []held {
	w := 0
	for _, h := range hs {
		if now.Sub(h.at) < HoldTTL {
			hs[w] = h
			w++
		}
	}
	clear(hs[w:])
	return hs[:w]
}

// HeldCount returns the number of currently held events.
func (g *Gate) HeldCount() int {
	g.hmu.Lock()
	defer g.hmu.Unlock()
	return len(g.held)
}

// Release re-resolves held events, in arrival order:
//   - at least HoldTTL old: dropped, whether or not the LID now resolves (absolute TTL);
//   - resolved and allowed: returned, with Chat/Sender rewritten from the LID to the PN;
//   - resolved but not allowed: dropped;
//   - still unresolved: kept.
//
// An event is returned only if its rewritten Chat equals the resolved PN chat.
func (g *Gate) Release(ctx context.Context) []model.Event {
	g.hmu.Lock()
	batch := g.held
	g.held = nil
	g.hmu.Unlock()
	if len(batch) == 0 {
		return nil
	}

	now := g.now()
	var out []model.Event
	var keep []held
	cache := map[types.JID]types.JID{}
	unresolved := map[types.JID]bool{}
	for _, h := range batch {
		if now.Sub(h.at) >= HoldTTL {
			continue
		}
		pn, ok := cache[h.lid]
		if !ok && !unresolved[h.lid] {
			pn, ok = g.Canonical(ctx, h.lid)
			if ok && h.lid.Server == types.HiddenUserServer {
				cache[h.lid] = pn
			} else {
				ok = false
				unresolved[h.lid] = true
			}
		}
		if !ok {
			keep = append(keep, h)
			continue
		}
		if len(g.projectsCanonical(pn)) == 0 {
			continue
		}
		ev := h.ev
		lidStr, pnStr := h.lid.String(), pn.String()
		ev.Chat = rewrite(ev.Chat, lidStr, pnStr)
		ev.Sender = rewrite(ev.Sender, lidStr, pnStr)
		if ev.Chat != pnStr {
			continue // defense in depth: the event must belong to the resolved chat
		}
		if ev.Quoted != nil {
			q := *ev.Quoted // copy: never mutate the caller's struct
			q.Sender = rewrite(q.Sender, lidStr, pnStr)
			ev.Quoted = &q
		}
		out = append(out, ev)
	}

	if len(keep) > 0 {
		g.hmu.Lock()
		g.held = append(keep, pruneExpired(g.held, now)...)
		if over := len(g.held) - HoldCap; over > 0 {
			g.held = append([]held(nil), g.held[over:]...)
		}
		g.hmu.Unlock()
	}
	return out
}

// rewrite replaces s with pn when s is the LID (with or without device suffix).
func rewrite(s, lid, pn string) string {
	if s == "" {
		return s
	}
	if s == lid {
		return pn
	}
	if j, err := types.ParseJID(s); err == nil && j.ToNonAD().String() == lid {
		return pn
	}
	return s
}
