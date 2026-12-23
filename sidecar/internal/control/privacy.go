package control

import (
	"context"
	"net/http"
	"strings"

	"github.com/furkanmeclis/pigeonhole/sidecar/internal/privacy"
)

// maskingState is the GET/PUT /api/privacy/masking body and the SSE `privacy` payload.
type maskingState struct {
	Config     privacy.Config `json:"config"`
	Categories []string       `json:"categories"` // every category, in display order
}

func (a *API) maskingState(ctx context.Context) maskingState {
	c := privacy.Load(ctx, a.d.Store)
	if c.Categories == nil {
		c.Categories = []string{}
	}
	return maskingState{Config: c, Categories: privacy.AllCategories}
}

func (a *API) getMasking(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, a.maskingState(r.Context()))
}

func (a *API) putMasking(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	a.ext.mu.Lock()
	defer a.ext.mu.Unlock()
	old := privacy.Load(ctx, a.d.Store)
	c := old
	if !decode(w, r, &c) { // partial: absent fields keep their current values
		return
	}
	if err := c.Validate(); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := privacy.Save(ctx, a.d.Store, c); err != nil {
		a.internal(w, err, "save extension config")
		return
	}
	a.audit(ctx, "settings.privacy", "masking", "ok", strings.Join(configChanges(old, c), "; "))
	st := a.maskingState(ctx)
	a.bus.pub(sseMsg{"privacy", st})
	writeJSON(w, http.StatusOK, st)
}
