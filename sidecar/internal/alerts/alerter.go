package alerts

import (
	"context"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"go.mau.fi/whatsmeow/types"

	"github.com/furkanmeclis/pigeonhole/sidecar/internal/model"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/store"
)

const (
	auditActor = "alerts"
	// NotifyEvery is the shortest interval between two notifications for the same chat.
	NotifyEvery = time.Minute
)

// Publisher fans events out to monitors (*monitor.Hub).
type Publisher interface {
	Publish(ev model.Event, projectIDs []string)
}

// Auditor writes audit rows (*store.DB).
type Auditor interface {
	Audit(ctx context.Context, e store.Entry) error
}

// Alerter sits between the ingest pipeline (and the transcription extension) and the monitor
// hub. Events it receives were already let through by the gate and stored. With alerts off it
// passes every event on unchanged.
type Alerter struct {
	next  Publisher
	audit Auditor
	now   func() time.Time

	cfg    atomic.Pointer[Config]
	match  atomic.Pointer[Matcher]
	notify atomic.Pointer[func(chat, keyword string)]

	mu   sync.Mutex
	last map[string]time.Time // chat -> last notification
}

// NewAlerter returns an Alerter with alerts off; call Set with the stored config.
func NewAlerter(next Publisher, audit Auditor, now func() time.Time) *Alerter {
	if now == nil {
		now = time.Now
	}
	a := &Alerter{next: next, audit: audit, now: now, last: map[string]time.Time{}}
	a.Set(Default())
	return a
}

// Set replaces the configuration (start-up and every change from the control API).
func (a *Alerter) Set(c Config) {
	a.cfg.Store(&c)
	a.match.Store(c.Matcher())
}

// SetNotifier sets the function that posts a notification (chat name, keyword).
func (a *Alerter) SetNotifier(fn func(chat, keyword string)) { a.notify.Store(&fn) }

// texts returns the parts of ev that are matched: message text (also of edits), media
// caption and transcript text. Quoted text belongs to another message and is not matched.
func texts(ev model.Event) string {
	var parts []string
	if ev.Text != "" {
		parts = append(parts, ev.Text)
	}
	if ev.Media != nil && ev.Media.Caption != "" {
		parts = append(parts, ev.Media.Caption)
	}
	if ev.Transcript != nil && ev.Transcript.Text != "" {
		parts = append(parts, ev.Transcript.Text)
	}
	return strings.Join(parts, "\n")
}

// Note is what hello tells an agent when alerts are on for one of its projects.
const Note = "Events whose text matches one of the owner's keywords carry alert.keywords; open_monitor with alerts_only=true delivers only those (and history events)."

// Active reports whether any keyword applies to one of projectIDs.
func (a *Alerter) Active(projectIDs []string) bool {
	m := a.match.Load()
	if m.Empty() {
		return false
	}
	for _, c := range m.words {
		if appliesTo(c.w, projectIDs) {
			return true
		}
	}
	return false
}

// AlertFor returns the alert ev carries for a monitor of projectID (nil if none). Used for
// events replayed from storage.
func (a *Alerter) AlertFor(ev model.Event, projectID string) *model.Alert {
	m := a.match.Load()
	if m.Empty() {
		return nil
	}
	ws := m.Match(texts(ev), []string{projectID})
	if len(ws) == 0 {
		return nil
	}
	return alertOf(ws)
}

func alertOf(ws []Word) *model.Alert {
	al := &model.Alert{Keywords: make([]string, len(ws))}
	for i, w := range ws {
		al.Keywords[i] = w.Text
	}
	return al
}

// Publish tags, audits, notifies and publishes a live event.
func (a *Alerter) Publish(ev model.Event, projects []string) { a.publish(ev, projects, true) }

// PublishHistory tags and publishes an event from a history sync without auditing or
// notifying: old messages must not raise alerts.
func (a *Alerter) PublishHistory(ev model.Event, projects []string) { a.publish(ev, projects, false) }

func (a *Alerter) publish(ev model.Event, projects []string, live bool) {
	m := a.match.Load()
	text := ""
	if !m.Empty() && len(projects) > 0 {
		text = texts(ev)
	}
	if text == "" {
		a.next.Publish(ev, projects)
		return
	}
	// Words can be limited to projects, so the monitors of each project get their own set.
	groups := map[string][]string{} // joined keyword ids -> projects
	words := map[string][]Word{}
	var all []Word
	seen := map[string]bool{}
	for _, p := range projects {
		ws := m.Match(text, []string{p})
		var ids []string
		for _, w := range ws {
			ids = append(ids, w.ID)
			if !seen[w.ID] {
				seen[w.ID] = true
				all = append(all, w)
			}
		}
		k := strings.Join(ids, ",")
		groups[k] = append(groups[k], p)
		words[k] = ws
	}
	keys := make([]string, 0, len(groups))
	for k := range groups {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		out := ev
		if k != "" {
			out.Alert = alertOf(words[k])
		}
		a.next.Publish(out, groups[k])
	}
	if !live || len(all) == 0 {
		return
	}
	ids := make([]string, len(all))
	for i, w := range all {
		ids[i] = w.ID
	}
	if a.audit != nil {
		// keyword ids only: neither the message nor the keyword text is written
		_ = a.audit.Audit(context.Background(), store.Entry{Actor: auditActor, Action: "keyword.alert",
			Target: ev.Chat, Result: "ok", Detail: "keywords=" + strings.Join(ids, ",")})
	}
	cfg := a.cfg.Load()
	fn := a.notify.Load()
	if cfg == nil || !cfg.Notify || fn == nil || *fn == nil || !a.mayNotify(ev.Chat) {
		return
	}
	(*fn)(chatLabel(ev), all[0].Text)
}

func (a *Alerter) mayNotify(chat string) bool {
	now := a.now()
	a.mu.Lock()
	defer a.mu.Unlock()
	for c, t := range a.last {
		if now.Sub(t) >= NotifyEvery {
			delete(a.last, c)
		}
	}
	if _, ok := a.last[chat]; ok {
		return false
	}
	a.last[chat] = now
	return true
}

// chatLabel is the chat's name, or its number, or "WhatsApp contact" / "WhatsApp group".
func chatLabel(ev model.Event) string {
	if n := strings.TrimSpace(ev.ChatName); n != "" {
		return n
	}
	j, err := types.ParseJID(ev.Chat)
	if err == nil && j.Server == types.DefaultUserServer {
		return "+" + j.User
	}
	if err == nil && j.Server == types.HiddenUserServer {
		return "WhatsApp contact" // number hidden
	}
	return "WhatsApp group"
}
