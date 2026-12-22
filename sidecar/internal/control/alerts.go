package control

import (
	"context"
	"net/http"
	"strings"

	"github.com/furkanmeclis/pigeonhole/sidecar/internal/alerts"
)

// KeywordsSink receives every saved keyword configuration (*alerts.Alerter).
type KeywordsSink interface {
	Set(alerts.Config)
}

// keywordsState is the GET/PUT /api/alerts/keywords body and the SSE `alerts` payload.
type keywordsState struct {
	Config alerts.Config `json:"config"`
	Max    int           `json:"max_words"`
}

// keywordsPut is a partial update: absent fields keep their current values. words replaces
// the whole list; a word without id is new and gets one.
type keywordsPut struct {
	Enabled *bool          `json:"enabled"`
	Notify  *bool          `json:"notify"`
	Words   *[]alerts.Word `json:"words"`
}

// keywordAlert is the SSE `keyword_alert` payload: what the macOS notification shows. It never
// carries message text.
type keywordAlert struct {
	Chat    string `json:"chat"`
	Keyword string `json:"keyword"`
}

func (a *API) keywordsState(ctx context.Context) keywordsState {
	return keywordsState{Config: alerts.Load(ctx, a.d.Store), Max: alerts.MaxWords}
}

func (a *API) getKeywords(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, a.keywordsState(r.Context()))
}

// keywordsSummary is what the config audit row compares: flags and word ids, no word text.
func keywordsSummary(c alerts.Config) map[string]any {
	ids := make([]string, len(c.Words))
	for i, w := range c.Words {
		ids[i] = w.ID
	}
	return map[string]any{"enabled": c.Enabled, "notify": c.Notify, "words": ids}
}

func (a *API) putKeywords(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	a.ext.mu.Lock()
	defer a.ext.mu.Unlock()
	old := alerts.Load(ctx, a.d.Store)
	var in keywordsPut
	if !decode(w, r, &in) {
		return
	}
	c := old
	if in.Enabled != nil {
		c.Enabled = *in.Enabled
	}
	if in.Notify != nil {
		c.Notify = *in.Notify
	}
	if in.Words != nil {
		c.Words = append([]alerts.Word(nil), *in.Words...)
	}
	c.AssignIDs()
	if err := c.Validate(); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := alerts.Save(ctx, a.d.Store, c); err != nil {
		a.internal(w, err, "save extension config")
		return
	}
	if a.d.Keywords != nil {
		a.d.Keywords.Set(alerts.Load(ctx, a.d.Store))
	}
	a.audit(ctx, "settings.alerts", "keywords", "ok", strings.Join(configChanges(keywordsSummary(old), keywordsSummary(c)), "; "))
	st := a.keywordsState(ctx)
	a.bus.pub(sseMsg{"alerts", st})
	writeJSON(w, http.StatusOK, st)
}

// NotifyKeyword asks the shell to post a notification (SSE `keyword_alert`): the chat's name
// and the matched keyword, never the message.
func (a *API) NotifyKeyword(chat, keyword string) {
	a.bus.pub(sseMsg{"keyword_alert", keywordAlert{Chat: chat, Keyword: keyword}})
}
