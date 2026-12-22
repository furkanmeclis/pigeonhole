package control

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/furkanmeclis/pigeonhole/sidecar/internal/quiet"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/store"
)

// quietState is the GET/PUT /api/quiet-hours body and the SSE `quiet` payload.
type quietState struct {
	Config    quiet.Config `json:"config"`
	State     quiet.State  `json:"state"`
	MaxRanges int          `json:"max_ranges"`
	// Pending is the number of queued sends.
	Pending int `json:"pending"`
}

// quietPut is a partial update: absent fields keep their current values; days replaces the
// whole week.
type quietPut struct {
	Enabled *bool             `json:"enabled"`
	Mode    *string           `json:"mode"`
	Queue   *bool             `json:"queue"`
	Days    *[7][]quiet.Range `json:"days"`
}

// queueItemJSON is a queued send as the owner sees it: never its content.
type queueItemJSON struct {
	ID        string    `json:"id"`
	AgentID   string    `json:"agent_id"`
	Agent     string    `json:"agent"`
	Tool      string    `json:"tool"`
	Chat      string    `json:"chat"`
	Size      int       `json:"size"`
	CreatedAt time.Time `json:"created_at"`
	ExpiresAt time.Time `json:"expires_at"`
}

func (a *API) now() time.Time { return a.d.Clock() }

func (a *API) quietState(ctx context.Context) quietState {
	c := quiet.Load(ctx, a.d.Store)
	n := 0
	if l, err := a.d.Store.ListQueue(ctx); err == nil {
		n = len(l)
	}
	return quietState{Config: c, State: c.StateAt(a.now()), MaxRanges: quiet.MaxRanges, Pending: n}
}

func (a *API) getQuiet(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, a.quietState(r.Context()))
}

// quietSummary is what the config audit row compares.
func quietSummary(c quiet.Config) map[string]any {
	var days []string
	for i, rs := range c.Days {
		if len(rs) == 0 {
			continue
		}
		var parts []string
		for _, r := range rs {
			parts = append(parts, r.From+"-"+r.To)
		}
		days = append(days, quiet.DayNames[i][:3]+" "+strings.Join(parts, " "))
	}
	return map[string]any{"enabled": c.Enabled, "mode": c.Mode, "queue": c.Queue, "schedule": strings.Join(days, ", ")}
}

func (a *API) putQuiet(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	a.ext.mu.Lock()
	defer a.ext.mu.Unlock()
	old := quiet.Load(ctx, a.d.Store)
	if old.Broken() {
		old = quiet.Default()
	}
	var in quietPut
	if !decode(w, r, &in) {
		return
	}
	c := old
	if in.Enabled != nil {
		c.Enabled = *in.Enabled
	}
	if in.Mode != nil {
		c.Mode = *in.Mode
	}
	if in.Queue != nil {
		c.Queue = *in.Queue
	}
	if in.Days != nil {
		c.Days = *in.Days
	}
	if err := c.Validate(); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := quiet.Save(ctx, a.d.Store, c); err != nil {
		a.internal(w, err, "save quiet hours")
		return
	}
	a.audit(ctx, "settings.quiet", "quiet_hours", "ok", strings.Join(configChanges(quietSummary(old), quietSummary(c)), "; "))
	if a.d.QuietChanged != nil {
		a.d.QuietChanged()
	}
	st := a.quietState(ctx)
	a.mu.Lock()
	a.lastQuietOpen = &st.State.Open
	a.mu.Unlock()
	a.bus.pub(sseMsg{"quiet", st})
	writeJSON(w, http.StatusOK, st)
}

// TickQuiet publishes the quiet hours state when sending just opened or closed (the app calls
// it every minute), so the UI and the tray follow the schedule.
func (a *API) TickQuiet(ctx context.Context) {
	st := a.quietState(ctx)
	a.mu.Lock()
	changed := a.lastQuietOpen == nil || *a.lastQuietOpen != st.State.Open
	a.lastQuietOpen = &st.State.Open
	a.mu.Unlock()
	if changed {
		a.bus.pub(sseMsg{"quiet", st})
	}
}

// PublishQueue tells the UI that the send queue changed (SSE `send_queue` {count}).
func (a *API) PublishQueue() {
	n := 0
	if l, err := a.d.Store.ListQueue(context.Background()); err == nil {
		n = len(l)
	}
	a.bus.pub(sseMsg{"send_queue", map[string]int{"count": n}})
}

func (a *API) listQueue(w http.ResponseWriter, r *http.Request) {
	qs, err := a.d.Store.ListQueue(r.Context())
	if err != nil {
		a.internal(w, err, "list send queue")
		return
	}
	out := make([]queueItemJSON, 0, len(qs))
	for _, q := range qs {
		out = append(out, queueItemJSON{q.ID, q.AgentID, q.AgentName, q.Tool, q.Chat, q.Size, q.CreatedAt, q.ExpiresAt})
	}
	writeJSON(w, http.StatusOK, out)
}

func (a *API) cancelQueued(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	q, err := a.d.Store.CancelSend(ctx, r.PathValue("id"), a.now())
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "queued send not found (already sent, cancelled or expired)")
		return
	}
	if err != nil {
		a.internal(w, err, "cancel queued send")
		return
	}
	a.audit(ctx, "queue.cancel", q.Chat, "cancelled", fmt.Sprintf("queue=%s tool=%s agent=%s", q.ID, q.Tool, q.AgentName))
	a.PublishQueue()
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// dropAgentSends fails the pending queued sends of an agent that lost access.
func (a *API) dropAgentSends(ctx context.Context, agentID, reason string) {
	qs, err := a.d.Store.FailAgentSends(ctx, agentID, reason, a.now())
	if err != nil {
		a.d.Log.Error().Err(err).Msg("control: dropping queued sends failed")
		return
	}
	for _, q := range qs {
		if err := a.d.Store.Audit(ctx, store.Entry{Actor: q.AgentName, Action: "queue.fail", Target: q.Chat, Result: "denied",
			Detail: fmt.Sprintf("queue=%s tool=%s reason=%s", q.ID, q.Tool, reason)}); err != nil {
			a.d.Log.Error().Err(err).Msg("control: audit failed")
		}
	}
	if len(qs) > 0 {
		a.PublishQueue()
	}
}
