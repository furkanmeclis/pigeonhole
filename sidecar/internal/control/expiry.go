package control

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/furkanmeclis/pigeonhole/sidecar/internal/store"
)

// MaxAgentLifetime bounds a time limit: at most this far ahead.
const MaxAgentLifetime = 366 * 24 * time.Hour

// expiryRecheck bounds how long the expiry loop sleeps without looking at the store.
const expiryRecheck = time.Hour

// validExpiry checks a requested time limit (nil = no limit): in the future, at most a year
// ahead. It writes a 400 and returns false otherwise.
func (a *API) validExpiry(w http.ResponseWriter, at *time.Time) bool {
	if at == nil {
		return true
	}
	now := a.now()
	if !at.After(now) {
		writeErr(w, http.StatusBadRequest, "expires_at must be in the future")
		return false
	}
	if at.After(now.Add(MaxAgentLifetime)) {
		writeErr(w, http.StatusBadRequest, "expires_at must be within a year")
		return false
	}
	return true
}

func expiryText(at *time.Time) string {
	if at == nil {
		return "none"
	}
	return at.UTC().Format(time.RFC3339)
}

// limitAgent sets a new agent's time limit; if that fails the agent is revoked (it must not
// keep access it was not meant to have).
func (a *API) limitAgent(ctx context.Context, ag *store.Agent, at *time.Time) error {
	if at == nil {
		return nil
	}
	if err := a.d.Store.SetAgentExpiry(ctx, ag.ID, at); err != nil {
		_ = a.d.Store.RevokeAgent(context.WithoutCancel(ctx), ag.ID)
		return err
	}
	t := *at
	ag.ExpiresAt = &t
	a.wakeExpiry()
	return nil
}

func (a *API) wakeExpiry() {
	select {
	case a.expiryWake <- struct{}{}:
	default:
	}
}

// setAgentExpiry is PUT /api/agents/{id}/expiry {"expires_at": RFC 3339 | null}: extend,
// shorten or remove an agent's time limit.
func (a *API) setAgentExpiry(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var in struct {
		ExpiresAt *time.Time `json:"expires_at"`
	}
	if !decode(w, r, &in) || !a.validExpiry(w, in.ExpiresAt) {
		return
	}
	id := r.PathValue("id")
	if err := a.d.Store.SetAgentExpiry(ctx, id, in.ExpiresAt); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "agent not found or no longer active")
			return
		}
		a.internal(w, err, "set agent expiry")
		return
	}
	a.audit(ctx, "agent.expiry", id, "ok", "expires_at="+expiryText(in.ExpiresAt))
	a.wakeExpiry()
	a.bus.pub(sseMsg{"agents", map[string]string{"changed": id}})
	ag, err := a.d.Store.AgentByID(ctx, id)
	if err != nil {
		a.internal(w, err, "load agent")
		return
	}
	writeJSON(w, http.StatusOK, toAgentJSON(ag))
}

// RunExpiry revokes agents whose time limit passed: once at start (agents that expired while
// the app was not running) and then when the next limit is due. It returns when ctx is done.
func (a *API) RunExpiry(ctx context.Context) {
	for {
		a.expireAgents(ctx)
		wait := expiryRecheck
		if next, ok, err := a.d.Store.NextAgentExpiry(ctx); err == nil && ok {
			if d := next.Sub(a.now()); d < wait {
				wait = d
			}
		}
		if wait < 0 {
			wait = 0
		}
		t := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-a.stop:
			t.Stop()
			return
		case <-t.C:
		case <-a.expiryWake:
			t.Stop()
		}
	}
}

func (a *API) expireAgents(ctx context.Context) {
	exp, err := a.d.Store.ExpireAgents(ctx, a.now())
	if err != nil {
		if ctx.Err() == nil {
			a.d.Log.Error().Err(err).Msg("control: agent expiry failed")
		}
		return
	}
	for _, ag := range exp {
		a.d.Hub.CloseAgent(ag.ID)
		a.audit(ctx, "agent.expire", ag.ID, "ok", "name="+ag.Name+" expires_at="+expiryText(ag.ExpiresAt))
		a.dropAgentSends(ctx, ag.ID, "agent access expired")
	}
	if len(exp) > 0 {
		a.bus.pub(sseMsg{"agents", map[string]int{"expired": len(exp)}})
	}
}
