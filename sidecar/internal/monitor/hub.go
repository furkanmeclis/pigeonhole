// Package monitor implements the monitor hub: agents open a monitor on a
// project and long-poll for new events of that project.
package monitor

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"sort"
	"sync"
	"time"

	"github.com/furkanmeclis/pigeonhole/sidecar/internal/model"
)

const (
	DefaultWait = 25 * time.Second
	MaxWait     = 55 * time.Second
	IdleTimeout = 10 * time.Minute
	BufferSize  = 500
	MaxPerAgent = 20
	// ReplayCap bounds a replay (open_monitor since). It stays below BufferSize so live events
	// arriving right after a full replay do not push replayed events out of the buffer.
	ReplayCap = 400
	// ReplayDedupTTL and ReplayDedupMax bound the per-monitor set of replayed keys: a live
	// Publish of an event that was already replayed (saved before the replay read, published
	// after it) is skipped once within this window.
	ReplayDedupTTL = 60 * time.Second
	ReplayDedupMax = 500
	// ClosedTTL and ClosedMax bound the record of monitors closed for a reason the agent must
	// be told (see Closed).
	ClosedTTL = time.Hour
	ClosedMax = 1000
)

// CloseReason says why a monitor was closed, for the agent that later asks for it.
type CloseReason int

const (
	// ReasonNone: no recorded reason (idle expiry, LRU eviction, membership change, ...).
	ReasonNone CloseReason = iota
	// ReasonAccessRemoved: the owner took the monitor's project away from the agent.
	ReasonAccessRemoved
)

// Tombstone records a monitor closed for a reason (see Closed).
type Tombstone struct {
	AgentID, ProjectID string
	Reason             CloseReason
	At                 time.Time
}

// evKey identifies an event for de-duplication.
type evKey struct{ chat, id, typ string }

func keyOf(e model.Event) evKey { return evKey{e.Chat, e.ID, e.Type} }

var (
	ErrNotFound = errors.New("monitor not found")
	ErrClosed   = errors.New("monitor closed")
	ErrBusy     = errors.New("monitor already has a pending wait")
)

// Batch is the result of a Wait: buffered events plus how many older events
// were dropped on buffer overflow since the previous Wait.
type Batch struct {
	Events  []model.Event
	Dropped int
}

// Info describes one open monitor.
type Info struct {
	ID, AgentID, ProjectID string
	OpenedAt, LastActive   time.Time
	Buffered               int
}

type mon struct {
	id, agent, project string
	seq                uint64
	opened, last       time.Time
	buf                []model.Event
	dropped            int
	excludeOwn         bool                // drop from_me events (Options.ExcludeOwn)
	alertsOnly         bool                // only keyword alerts and history events (Options.AlertsOnly)
	cursor             string              // where the agent can resume (StartCursor, Advance)
	pos                int64               // storage position of cursor
	floor              Position            // reached once the replay was handed over (StartCursor)
	replayed           map[evKey]time.Time // replayed keys -> expiry (Prepend/Publish de-dup)
	waiting            bool
	closed             bool
	notify             chan struct{} // cap 1, signalled on publish
	done               chan struct{} // closed on Close
}

// Hub is safe for concurrent use. No goroutine is spawned per Wait.
type Hub struct {
	clock func() time.Time
	mu    sync.Mutex
	mons  map[string]*mon
	seq   uint64
	gone  map[string]Tombstone // monitors closed with a reason, by id
}

// New returns a Hub; a nil clock means time.Now.
func New(clock func() time.Time) *Hub {
	if clock == nil {
		clock = time.Now
	}
	return &Hub{clock: clock, mons: map[string]*mon{}, gone: map[string]Tombstone{}}
}

func newID() string {
	b := make([]byte, 12)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return "mon_" + hex.EncodeToString(b)
}

// Options configure a monitor.
type Options struct {
	// ExcludeOwn drops events with FromMe set (they are still stored and audited elsewhere).
	ExcludeOwn bool
	// AlertsOnly keeps only events carrying a keyword alert, plus history_filled and
	// history_fill_failed events.
	AlertsOnly bool
}

// skip reports whether m filters ev out.
func (m *mon) skip(ev model.Event) bool {
	if m.excludeOwn && ev.FromMe {
		return true
	}
	return m.alertsOnly && ev.Alert == nil && ev.History == nil
}

// Open creates a monitor with default options (own messages included). See OpenWith.
func (h *Hub) Open(agentID, projectID string) string {
	return h.OpenWith(agentID, projectID, Options{})
}

// OpenWith creates a monitor. An agent may hold at most MaxPerAgent monitors; when
// exceeded, that agent's least-recently-used monitor is closed (its waiter, if
// any, gets ErrClosed).
func (h *Hub) OpenWith(agentID, projectID string, o Options) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	var mine []*mon
	for _, m := range h.mons {
		if m.agent == agentID {
			mine = append(mine, m)
		}
	}
	for len(mine) >= MaxPerAgent {
		lru := 0
		for i, m := range mine {
			l := mine[lru]
			if m.last.Before(l.last) || (m.last.Equal(l.last) && m.seq < l.seq) {
				lru = i
			}
		}
		h.closeLocked(mine[lru])
		mine = append(mine[:lru], mine[lru+1:]...)
	}
	now := h.clock()
	h.seq++
	m := &mon{id: newID(), agent: agentID, project: projectID, seq: h.seq, opened: now, last: now, excludeOwn: o.ExcludeOwn,
		alertsOnly: o.AlertsOnly, notify: make(chan struct{}, 1), done: make(chan struct{})}
	h.mons[m.id] = m
	return m.id
}

// Publish delivers ev to every monitor whose project is in projectIDs. Never blocks.
func (h *Hub) Publish(ev model.Event, projectIDs []string) {
	if len(projectIDs) == 0 {
		return
	}
	set := make(map[string]struct{}, len(projectIDs))
	for _, p := range projectIDs {
		set[p] = struct{}{}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	now := h.clock()
	for _, m := range h.mons {
		if _, ok := set[m.project]; !ok {
			continue
		}
		if m.skip(ev) {
			continue
		}
		if exp, ok := m.replayed[keyOf(ev)]; ok {
			delete(m.replayed, keyOf(ev))
			if now.Before(exp) {
				continue // already delivered by the replay
			}
		}
		if len(m.buf) >= BufferSize {
			// Drop the oldest by re-slicing (O(1)); the dropped slots are zeroed so their
			// events can be collected, and append reallocates only occasionally (amortized
			// O(1) instead of copying the whole buffer on every overflow).
			n := len(m.buf) - BufferSize + 1
			clear(m.buf[:n])
			m.buf = m.buf[n:]
			m.dropped += n
		}
		m.buf = append(m.buf, ev)
		select {
		case m.notify <- struct{}{}:
		default:
		}
	}
}

// Prepend queues evs (oldest first) ahead of the monitor's buffered live events, e.g. events
// replayed from storage on open. Own events are filtered like Publish does, and an event
// already buffered (same chat, id and type) is skipped. The keys of the queued events are
// remembered for ReplayDedupTTL (at most ReplayDedupMax, newest kept) so that a later Publish
// of the same event is not delivered twice. Returns the events actually queued; nil if the
// monitor does not exist. Callers keep evs within ReplayCap.
func (h *Hub) Prepend(monitorID string, evs []model.Event) []model.Event {
	h.mu.Lock()
	defer h.mu.Unlock()
	m, ok := h.mons[monitorID]
	if !ok {
		return nil
	}
	have := make(map[evKey]struct{}, len(m.buf))
	for _, e := range m.buf {
		have[keyOf(e)] = struct{}{}
	}
	var add []model.Event
	for _, e := range evs {
		if m.skip(e) {
			continue
		}
		if _, dup := have[keyOf(e)]; dup {
			continue
		}
		add = append(add, e)
	}
	if len(add) == 0 {
		return nil
	}
	now := h.clock()
	if m.replayed == nil {
		m.replayed = map[evKey]time.Time{}
	}
	for k, exp := range m.replayed {
		if !now.Before(exp) {
			delete(m.replayed, k)
		}
	}
	from := max(0, len(add)-ReplayDedupMax) // the newest are the likeliest to be re-published
	for _, e := range add[from:] {
		if len(m.replayed) >= ReplayDedupMax {
			break
		}
		m.replayed[keyOf(e)] = now.Add(ReplayDedupTTL)
	}
	m.buf = append(append(make([]model.Event, 0, len(add)+len(m.buf)), add...), m.buf...)
	select {
	case m.notify <- struct{}{}:
	default:
	}
	return add
}

// Position is a place in the message store: a message id and its storage position.
type Position struct {
	ID  string
	Row int64
}

// StartCursor sets a new monitor's cursor. now is the newest stored message when the monitor
// was opened. since is where the agent asked to resume from: it stays the cursor until the
// queued replay is handed over (Advance). Without a queued replay pass since "": the cursor is
// then now.
func (h *Hub) StartCursor(monitorID, since string, now Position) {
	h.mu.Lock()
	defer h.mu.Unlock()
	m, ok := h.mons[monitorID]
	if !ok {
		return
	}
	m.floor = now
	if since == "" {
		m.cursor, m.pos = now.ID, now.Row
	} else {
		m.cursor, m.pos = since, -1
	}
}

// Advance moves the cursor after a batch was handed to the agent; p is the batch's message
// stored last (zero if it held none). The cursor never moves back: an edit of an old message
// leaves it where it is.
func (h *Hub) Advance(monitorID string, p Position) {
	h.mu.Lock()
	defer h.mu.Unlock()
	m, ok := h.mons[monitorID]
	if !ok {
		return
	}
	if p.ID == "" || p.Row < m.floor.Row {
		p = m.floor
	}
	if p.ID != "" && p.Row > m.pos {
		m.cursor, m.pos = p.ID, p.Row
	}
}

// Cursor returns where the agent can resume ("" if the monitor is unknown).
func (h *Hub) Cursor(monitorID string) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	if m, ok := h.mons[monitorID]; ok {
		return m.cursor
	}
	return ""
}

func clampWait(d time.Duration) time.Duration {
	if d <= 0 {
		return DefaultWait
	}
	if d > MaxWait {
		return MaxWait
	}
	return d
}

func (m *mon) drain() Batch {
	b := Batch{Events: m.buf, Dropped: m.dropped}
	m.buf, m.dropped = nil, 0
	return b
}

// Wait returns buffered events immediately, else blocks until an event, the
// (clamped) timeout (empty Batch, nil error), ctx done (ctx.Err()) or monitor
// close (ErrClosed). Monitors owned by another agent look like ErrNotFound.
// Only one Wait per monitor may be pending; another returns ErrBusy.
func (h *Hub) Wait(ctx context.Context, agentID, monitorID string, timeout time.Duration) (Batch, error) {
	h.mu.Lock()
	m, ok := h.mons[monitorID]
	if !ok || m.agent != agentID {
		h.mu.Unlock()
		return Batch{}, ErrNotFound
	}
	if m.waiting {
		h.mu.Unlock()
		return Batch{}, ErrBusy
	}
	m.last = h.clock()
	if len(m.buf) > 0 || m.dropped > 0 {
		b := m.drain()
		h.mu.Unlock()
		return b, nil
	}
	m.waiting = true
	select { // clear stale signal
	case <-m.notify:
	default:
	}
	h.mu.Unlock()

	timer := time.NewTimer(clampWait(timeout))
	defer timer.Stop()
	var werr error
wait:
	for {
		select {
		case <-m.notify:
			h.mu.Lock()
			has := len(m.buf) > 0 || m.dropped > 0
			h.mu.Unlock()
			if has {
				break wait
			}
		case <-timer.C:
			break wait
		case <-ctx.Done():
			werr = ctx.Err()
			break wait
		case <-m.done:
			break wait
		}
	}

	h.mu.Lock()
	defer h.mu.Unlock()
	m.waiting = false
	if m.closed {
		return Batch{}, ErrClosed
	}
	m.last = h.clock()
	if werr != nil {
		return Batch{}, werr
	}
	return m.drain(), nil
}

func (h *Hub) closeLocked(m *mon) {
	if m.closed {
		return
	}
	m.closed = true
	close(m.done)
	delete(h.mons, m.id)
}

func (h *Hub) closeWhere(pred func(*mon) bool) {
	h.closeWhereWhy(ReasonNone, pred)
}

// closeWhereWhy closes the matching monitors and, for a real reason, remembers it.
func (h *Hub) closeWhereWhy(why CloseReason, pred func(*mon) bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	now := h.clock()
	for _, m := range h.mons {
		if pred(m) {
			h.closeLocked(m)
			if why != ReasonNone {
				h.gone[m.id] = Tombstone{AgentID: m.agent, ProjectID: m.project, Reason: why, At: now}
			}
		}
	}
	h.pruneGoneLocked(now)
}

// pruneGoneLocked drops expired tombstones and, past ClosedMax, the oldest ones.
func (h *Hub) pruneGoneLocked(now time.Time) {
	for id, t := range h.gone {
		if now.Sub(t.At) >= ClosedTTL {
			delete(h.gone, id)
		}
	}
	for len(h.gone) > ClosedMax {
		var oldID string
		var old time.Time
		for id, t := range h.gone {
			if oldID == "" || t.At.Before(old) {
				oldID, old = id, t.At
			}
		}
		delete(h.gone, oldID)
	}
}

// Closed reports why the agent's monitor was closed, if it was closed for a recorded reason
// within ClosedTTL. Another agent's monitor is never reported.
func (h *Hub) Closed(agentID, monitorID string) (Tombstone, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	t, ok := h.gone[monitorID]
	if !ok || t.AgentID != agentID || h.clock().Sub(t.At) >= ClosedTTL {
		return Tombstone{}, false
	}
	return t, true
}

// Close closes one monitor, waking its waiter with ErrClosed.
func (h *Hub) Close(monitorID string) {
	h.closeWhere(func(m *mon) bool { return m.id == monitorID })
}

// CloseFor closes one monitor and records why (see Closed).
func (h *Hub) CloseFor(monitorID string, why CloseReason) {
	h.closeWhereWhy(why, func(m *mon) bool { return m.id == monitorID })
}

// CloseAgent closes all monitors of an agent.
func (h *Hub) CloseAgent(agentID string) {
	h.closeWhere(func(m *mon) bool { return m.agent == agentID })
}

// CloseAgentExcept closes the agent's monitors on projects not in keep (e.g. the owner took
// projects away from the agent). Their waiters get ErrClosed, and Closed reports
// ReasonAccessRemoved for them.
func (h *Hub) CloseAgentExcept(agentID string, keep []string) {
	set := make(map[string]struct{}, len(keep))
	for _, p := range keep {
		set[p] = struct{}{}
	}
	h.closeWhereWhy(ReasonAccessRemoved, func(m *mon) bool {
		_, ok := set[m.project]
		return m.agent == agentID && !ok
	})
}

// CloseProject closes all monitors on a project (e.g. membership changed).
func (h *Hub) CloseProject(projectID string) {
	h.closeWhere(func(m *mon) bool { return m.project == projectID })
}

// Sweep closes monitors idle for IdleTimeout or longer (per the injected clock).
// A monitor with a Wait pending is never idle.
func (h *Hub) Sweep() {
	now := h.clock()
	h.closeWhere(func(m *mon) bool { return !m.waiting && now.Sub(m.last) >= IdleTimeout })
	h.mu.Lock()
	h.pruneGoneLocked(now)
	h.mu.Unlock()
}

// Active lists open monitors sorted by OpenedAt (then creation order).
func (h *Hub) Active() []Info {
	h.mu.Lock()
	ms := make([]*mon, 0, len(h.mons))
	for _, m := range h.mons {
		ms = append(ms, m)
	}
	sort.Slice(ms, func(i, j int) bool {
		if !ms[i].opened.Equal(ms[j].opened) {
			return ms[i].opened.Before(ms[j].opened)
		}
		return ms[i].seq < ms[j].seq
	})
	out := make([]Info, len(ms))
	for i, m := range ms {
		out[i] = Info{m.id, m.agent, m.project, m.opened, m.last, len(m.buf)}
	}
	h.mu.Unlock()
	return out
}
