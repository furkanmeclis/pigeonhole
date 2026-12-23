package mcpserver

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"go.mau.fi/whatsmeow/types"

	"github.com/furkanmeclis/pigeonhole/sidecar/internal/alerts"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/histfill"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/model"
)

type fillCall struct {
	chat  types.JID
	since time.Time
	actor string
}

type fakeFiller struct {
	mu    sync.Mutex
	calls []fillCall
	st    histfill.Status
	err   error
}

func (f *fakeFiller) Start(_ context.Context, chat types.JID, since time.Time, actor string) (histfill.Status, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, fillCall{chat, since, actor})
	if f.err != nil {
		return "", f.err
	}
	if f.st == "" {
		return histfill.Requested, nil
	}
	return f.st, nil
}

func TestMCP_FetchHistory(t *testing.T) {
	e := newEnv(t)
	cs := e.session(e.tokA, true)
	var out fetchHistoryOut
	decode(t, e.call(cs, "fetch_history", map[string]any{"chat": "+905321111111"}), &out)
	if out.Status != "requested" || out.Chat != chatA1 || len(e.hf.calls) != 1 {
		t.Fatalf("%+v %+v", out, e.hf.calls)
	}
	c := e.hf.calls[0]
	if c.chat.String() != chatA1 || c.actor != "agent-a" || time.Since(c.since) < 7*24*time.Hour-time.Minute || time.Since(c.since) > 7*24*time.Hour+time.Minute {
		t.Fatalf("%+v", c)
	}
	if a := e.lastAudit("agent-a", "fetch_history"); a.Result != "ok" || a.Target != chatA1 || !strings.Contains(a.Detail, "days=7") {
		t.Fatalf("%+v", a)
	}
	// scope: another project's chat, and a chat in no project, are refused before any request
	wantErr(t, e.call(cs, "fetch_history", map[string]any{"chat": chatB1}), "not permitted")
	wantErr(t, e.call(cs, "fetch_history", map[string]any{"chat": "905329999999"}), "not permitted")
	wantErr(t, e.call(cs, "fetch_history", map[string]any{"chat": chatA1, "days": 31}), "days must be 1-30")
	if len(e.hf.calls) != 1 {
		t.Fatal("refused calls reached the phone")
	}
	// busy and not connected
	e.hf.err = histfill.ErrBusy
	wantErr(t, e.call(cs, "fetch_history", map[string]any{"chat": chatA1}), "already running")
	e.hf.err = histfill.ErrNotConnected
	wantErr(t, e.call(cs, "fetch_history", map[string]any{"chat": chatA1}), "not connected")
	e.hf.err = nil
	// 3 per hour per agent (only sent requests count)
	decode(t, e.call(cs, "fetch_history", map[string]any{"chat": groupA1, "days": 1}), &out)
	decode(t, e.call(cs, "fetch_history", map[string]any{"chat": chatA1, "days": 30}), &out)
	wantErr(t, e.call(cs, "fetch_history", map[string]any{"chat": chatA1}), "limit reached")
	if a := e.lastAudit("agent-a", "fetch_history"); a.Result != "denied" {
		t.Fatalf("%+v", a)
	}
	// another agent has its own budget
	csB := e.session(e.tokB, true)
	decode(t, e.call(csB, "fetch_history", map[string]any{"chat": chatB1}), &out)
	// read-only agents may fetch (read permission)
	csRO := e.session(e.tokRO, true)
	decode(t, e.call(csRO, "fetch_history", map[string]any{"chat": chatA1}), &out)
}

func TestMCP_FetchHistoryKillSwitch(t *testing.T) {
	e := newEnv(t)
	cs := e.session(e.tokA, true)
	e.lim.SetKill(true) // sending paused only: reading (and fetching) still works
	var out fetchHistoryOut
	decode(t, e.call(cs, "fetch_history", map[string]any{"chat": chatA1}), &out)
	e.lim.SetBlockReads(true)
	wantErr(t, e.call(cs, "fetch_history", map[string]any{"chat": chatA1}), msgAccessPaused)
	if len(e.hf.calls) != 1 {
		t.Fatal("blocked call reached the phone")
	}
}

func TestMCP_FetchHistoryUnavailable(t *testing.T) {
	e := newEnv(t)
	e.srvInt.d.History = nil
	cs := e.session(e.tokA, true)
	wantErr(t, e.call(cs, "fetch_history", map[string]any{"chat": chatA1}), msgFetchOff)
}

func TestMCP_GetHistorySinceAndDays(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	now := time.Now()
	for i := 0; i < 10; i++ { // one message per day, 0..9 days old
		ev := model.Event{ID: "D" + string(rune('0'+i)), Chat: chatA1, Sender: chatA1, TS: now.Add(-time.Duration(i)*24*time.Hour - time.Hour), Type: "text", Text: "x"}
		if err := e.db.SaveMessage(ctx, ev); err != nil {
			t.Fatal(err)
		}
	}
	cs := e.session(e.tokA, true)
	var out struct {
		Events []model.Event
		More   bool
	}
	decode(t, e.call(cs, "get_history", map[string]any{"project_id": e.p1.ID, "chat": chatA1, "days": 7}), &out)
	if len(out.Events) != 7 || out.More || out.Events[0].ID != "D6" || out.Events[6].ID != "D0" {
		t.Fatalf("%d %v", len(out.Events), out.More)
	}
	decode(t, e.call(cs, "get_history", map[string]any{"project_id": e.p1.ID, "chat": chatA1, "days": 7, "limit": 3}), &out)
	if len(out.Events) != 3 || !out.More || out.Events[0].ID != "D2" {
		t.Fatalf("%+v", out)
	}
	since := now.Add(-3 * 24 * time.Hour).UTC().Format(time.RFC3339)
	decode(t, e.call(cs, "get_history", map[string]any{"project_id": e.p1.ID, "chat": chatA1, "since": since}), &out)
	if len(out.Events) != 3 {
		t.Fatalf("%d", len(out.Events))
	}
	wantErr(t, e.call(cs, "get_history", map[string]any{"project_id": e.p1.ID, "chat": chatA1, "since": since, "days": 2}), "not both")
	wantErr(t, e.call(cs, "get_history", map[string]any{"project_id": e.p1.ID, "chat": chatA1, "days": 0, "since": "yesterday"}), "invalid since")
	wantErr(t, e.call(cs, "get_history", map[string]any{"project_id": e.p1.ID, "chat": chatA1, "days": 31}), "days must be 1-30")
	// without since/days the output keeps its old shape (no "more" key)
	r := e.call(cs, "get_history", map[string]any{"project_id": e.p1.ID, "chat": chatA1, "limit": 1})
	if strings.Contains(text(r), `"more"`) {
		t.Fatal(text(r))
	}
}

func (e *env) setKeywords(words ...alerts.Word) {
	e.t.Helper()
	c := alerts.Default()
	c.Enabled, c.Words = true, words
	c.AssignIDs()
	if err := alerts.Save(context.Background(), e.db, c); err != nil {
		e.t.Fatal(err)
	}
	e.kw.Set(alerts.Load(context.Background(), e.db))
}

func TestMCP_KeywordAlertsMonitor(t *testing.T) {
	e := newEnv(t)
	cs := e.session(e.tokA, true)
	var h helloOut
	decode(t, e.call(cs, "hello", map[string]any{"client": "c", "purpose": "p"}), &h)
	if strings.Contains(strings.Join(h.Features, ","), "keyword_alerts") {
		t.Fatal("keywords listed while off")
	}
	e.setKeywords(alerts.Word{Text: "acil"})
	decode(t, e.call(cs, "hello", map[string]any{"client": "c", "purpose": "p"}), &h)
	if !strings.Contains(strings.Join(h.Features, ","), "keyword_alerts") {
		t.Fatalf("%+v", h)
	}
	// replay: a stored matching message gets its alert on the replayed copy
	old := model.Event{ID: "R1", Chat: chatA1, Sender: chatA1, TS: time.Now().Add(-time.Minute), Type: "text", Text: "ACİL dönüş"}
	plain := model.Event{ID: "R2", Chat: chatA1, Sender: chatA1, TS: time.Now().Add(-30 * time.Second), Type: "text", Text: "merhaba"}
	for _, ev := range []model.Event{old, plain} {
		if err := e.db.SaveMessage(context.Background(), ev); err != nil {
			t.Fatal(err)
		}
	}
	var om monitorOut
	decode(t, e.call(cs, "open_monitor", map[string]any{"project_id": e.p1.ID, "alerts_only": true,
		"since": time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)}), &om)
	if om.Replayed != 1 {
		t.Fatalf("%+v", om)
	}
	// live: stored, then through the alerter, as the pipeline does
	for _, ev := range []model.Event{
		{ID: "L1", Chat: chatA1, Sender: chatA1, TS: time.Now(), Type: "text", Text: "normal"},
		{ID: "L2", Chat: chatA1, Sender: chatA1, TS: time.Now(), Type: "text", Text: "acil!"},
	} {
		if err := e.db.SaveMessage(context.Background(), ev); err != nil {
			t.Fatal(err)
		}
		e.kw.Publish(ev, []string{e.p1.ID})
	}
	e.hub.Publish(model.Event{Chat: chatA1, TS: time.Now(), Type: "history_filled", History: &model.HistoryFill{Count: 5}}, []string{e.p1.ID})
	var out eventsOut
	decode(t, e.call(cs, "wait_for_messages", map[string]any{"monitor_id": om.MonitorID, "timeout_s": 2}), &out)
	if len(out.Events) != 3 || out.Events[0].ID != "R1" || out.Events[1].ID != "L2" || out.Events[2].Type != "history_filled" {
		t.Fatalf("%+v", out.Events)
	}
	for _, ev := range out.Events[:2] {
		if ev.Alert == nil || ev.Alert.Keywords[0] != "acil" {
			t.Fatalf("%+v", ev)
		}
	}
	if out.Cursor != "L2" {
		t.Fatalf("history events are no cursor: %q", out.Cursor)
	}
	if a := e.lastAudit("alerts", "keyword.alert"); a.Target != chatA1 || !strings.HasPrefix(a.Detail, "keywords=kw_") || strings.Contains(a.Detail, "acil") {
		t.Fatalf("%+v", a)
	}
	if a := e.lastAudit("agent-a", "open_monitor"); !strings.Contains(a.Detail, "alerts_only=true") {
		t.Fatalf("%+v", a)
	}
}

func TestMCP_KeywordAlertMasked(t *testing.T) {
	e := newEnv(t)
	e.setRedact(true)
	e.setKeywords(alerts.Word{Text: "iban"})
	cs := e.session(e.tokA, true)
	var om monitorOut
	decode(t, e.call(cs, "open_monitor", map[string]any{"project_id": e.p1.ID, "alerts_only": true}), &om)
	e.kw.Publish(model.Event{ID: "M1", Chat: chatA1, Sender: chatA1, TS: time.Now(), Type: "text", Text: "IBAN " + testIBAN}, []string{e.p1.ID})
	var out eventsOut
	decode(t, e.call(cs, "wait_for_messages", map[string]any{"monitor_id": om.MonitorID, "timeout_s": 2}), &out)
	if len(out.Events) != 1 || out.Events[0].Text != "IBAN [IBAN]" || out.Events[0].Alert == nil {
		t.Fatalf("matched on the original, delivered masked: %+v", out.Events)
	}
}
