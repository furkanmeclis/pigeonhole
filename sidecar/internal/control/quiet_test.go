package control

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/furkanmeclis/pigeonhole/sidecar/internal/quiet"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/store"
)

func TestQuiet_GetDefaultsOff(t *testing.T) {
	e := newAPIEnv(t)
	var st quietState
	e.ok("GET", "/api/quiet-hours", nil, &st)
	if st.Config.Enabled || st.Config.Mode != quiet.ModeAllow || !st.State.Open || st.MaxRanges != 6 || st.Config.Days[0] == nil {
		t.Fatalf("%+v", st)
	}
	var status map[string]any
	e.ok("GET", "/api/status", nil, &status)
	if q, ok := status["quiet"].(map[string]any); !ok || q["open"] != true {
		t.Fatalf("status quiet %+v", status["quiet"])
	}
}

func TestQuiet_PutValidatesSavesAuditsAndStreams(t *testing.T) {
	e := newAPIEnv(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	lines := (&extEnv{apiEnv: e}).events(ctx)
	code, b := e.req("PUT", "/api/quiet-hours", map[string]any{"enabled": true}, nil)
	if code != 400 || !strings.Contains(string(b), "at least one range") {
		t.Fatalf("%d %s", code, b)
	}
	days := [7][]quiet.Range{{{From: "09:00", To: "12:00"}, {From: "11:00", To: "13:00"}}}
	if code, b := e.req("PUT", "/api/quiet-hours", map[string]any{"days": days}, nil); code != 400 || !strings.Contains(string(b), "overlap") {
		t.Fatalf("%d %s", code, b)
	}
	days = [7][]quiet.Range{{{From: "09:00", To: "18:00"}}, {{From: "09:00", To: "18:00"}}}
	var st quietState
	e.ok("PUT", "/api/quiet-hours", map[string]any{"enabled": true, "days": days, "queue": true}, &st)
	if !st.Config.Enabled || !st.Config.Queue || len(st.Config.Days[1]) != 1 {
		t.Fatalf("%+v", st)
	}
	e.ok("PUT", "/api/quiet-hours", map[string]any{"mode": "block"}, &st)
	if st.Config.Mode != "block" || !st.Config.Enabled || len(st.Config.Days[0]) != 1 {
		t.Fatalf("partial %+v", st)
	}
	a := e.lastAudit("settings.quiet")
	if a.Result != "ok" || !strings.Contains(a.Detail, "mode=block") {
		t.Fatalf("%+v", a)
	}
	waitFor(t, lines, "event: quiet")
}

func TestQuiet_QueueListCancelAndRevoke(t *testing.T) {
	e := newAPIEnv(t)
	ctx := context.Background()
	p, _ := e.db.CreateProject(ctx, "P", "")
	ag, _, _ := e.db.CreateAgent(ctx, "bot", true, []string{p.ID})
	now := time.Now()
	q1, _ := e.db.QueueSend(ctx, store.QueuedSend{AgentID: ag.ID, Tool: "send_message", Chat: "c@s.whatsapp.net", Payload: []byte(`{"text":"secret"}`), CreatedAt: now, ExpiresAt: now.Add(time.Hour)}, 10, 10)
	e.db.QueueSend(ctx, store.QueuedSend{AgentID: ag.ID, Tool: "mark_read", Chat: "c@s.whatsapp.net", Payload: []byte(`{}`), CreatedAt: now, ExpiresAt: now.Add(time.Hour)}, 10, 10)
	code, b := e.req("GET", "/api/send-queue", nil, nil)
	if code != 200 || strings.Contains(string(b), "secret") || !strings.Contains(string(b), `"agent":"bot"`) {
		t.Fatalf("%d %s", code, b)
	}
	e.ok("POST", "/api/send-queue/"+q1.ID+"/cancel", nil, nil)
	if code, _ := e.req("POST", "/api/send-queue/"+q1.ID+"/cancel", nil, nil); code != 404 {
		t.Fatalf("second cancel %d", code)
	}
	if a := e.lastAudit("queue.cancel"); a.Actor != UserActor || !strings.Contains(a.Detail, q1.ID) {
		t.Fatalf("%+v", a)
	}
	e.ok("POST", "/api/agents/"+ag.ID+"/revoke", nil, nil)
	if l, _ := e.db.ListQueue(ctx); len(l) != 0 {
		t.Fatal("revoked agent keeps queued sends")
	}
	if a := e.lastAudit("queue.fail"); a.Actor != "bot" || !strings.Contains(a.Detail, "agent revoked") {
		t.Fatalf("%+v", a)
	}
}
