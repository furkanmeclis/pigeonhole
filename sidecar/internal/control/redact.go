package control

import (
	"context"
	"net/http"
	"strings"

	"github.com/furkanmeclis/pigeonhole/sidecar/internal/ext/redact"
)

// redactState is the GET/PUT /api/extensions/redact body and the SSE `extensions` payload
// for the masking extension (told apart from transcription's by id).
type redactState struct {
	ID         string        `json:"id"`
	Config     redact.Config `json:"config"`
	Categories []string      `json:"categories"` // every category, in display order
}

func (a *API) redactState(ctx context.Context) redactState {
	c := redact.Load(ctx, a.d.Store)
	if c.Categories == nil {
		c.Categories = []string{}
	}
	return redactState{ID: "redact", Config: c, Categories: redact.AllCategories}
}

func (a *API) getRedact(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, a.redactState(r.Context()))
}

func (a *API) putRedact(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	a.ext.mu.Lock()
	defer a.ext.mu.Unlock()
	old := redact.Load(ctx, a.d.Store)
	c := old
	if !decode(w, r, &c) { // partial: absent fields keep their current values
		return
	}
	if err := c.Validate(); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := redact.Save(ctx, a.d.Store, c); err != nil {
		a.internal(w, err, "save extension config")
		return
	}
	a.audit(ctx, "extension.config", "redact", "ok", strings.Join(configChanges(old, c), "; "))
	st := a.redactState(ctx)
	a.bus.pub(sseMsg{"extensions", st})
	writeJSON(w, http.StatusOK, st)
}
