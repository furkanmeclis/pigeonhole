package mcpserver

import (
	"context"
	"encoding/base64"
	"strings"
	"testing"
	"time"

	"github.com/furkanmeclis/pigeonhole/sidecar/internal/quiet"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/store"
)

// weekdayHours: agents may send Monday–Friday 09:00–18:00 (local time of the test clock).
func weekdayHours(queue bool) *quiet.Config {
	c := quiet.Default()
	c.Enabled, c.Mode, c.Queue = true, quiet.ModeAllow, queue
	for d := 0; d < 5; d++ {
		c.Days[d] = []quiet.Range{{From: "09:00", To: "18:00"}}
	}
	return &c
}

var (
	mondayEarly = time.Date(2026, 12, 28, 8, 30, 0, 0, time.Local) // closed; within the session idle time of 09:00
	monday0900  = time.Date(2026, 12, 28, 9, 0, 0, 0, time.Local)
)

func TestQuiet_RefusesWithReopenTime(t *testing.T) {
	e := newEnv(t)
	e.saveMsg("Q1", chatA1, "x", nil)
	e.quiet.Store(weekdayHours(false))
	e.setNow(mondayEarly)
	cs := e.session(e.tokA, true)
	want := "Sending is paused by quiet hours until 09:00 (" + quiet.ZoneName(monday0900) + ") on Mon 2026-12-28 (" + monday0900.Format(time.RFC3339) + "). Do not retry before then."
	wantErr(t, e.call(cs, "send_message", map[string]any{"chat": chatA1, "text": "hi"}), want)
	wantErr(t, e.call(cs, "send_reaction", map[string]any{"message_id": "Q1", "emoji": "👍"}), want)
	wantErr(t, e.call(cs, "send_media", map[string]any{"chat": chatA1, "data_base64": base64.StdEncoding.EncodeToString(pngBytes)}), want)
	wantErr(t, e.call(cs, "mark_read", map[string]any{"message_id": "Q1"}), want)
	if e.snd.count() != 0 {
		t.Fatalf("sender called %+v", e.snd.all())
	}
	a := e.lastAudit("agent-a", "send_message")
	if a.Result != "denied" || !strings.Contains(a.Detail, "reason=quiet_hours") {
		t.Fatalf("%+v", a)
	}
	// Reads are not affected.
	if r := e.call(cs, "get_history", map[string]any{"project_id": e.p1.ID, "chat": chatA1}); r.IsError {
		t.Fatal(text(r))
	}
	// Open again: sends go out.
	e.setNow(monday0900)
	if r := e.call(cs, "send_message", map[string]any{"chat": chatA1, "text": "hi"}); r.IsError {
		t.Fatal(text(r))
	}
}

func TestQuiet_PermissionCheckedBeforeQuiet(t *testing.T) {
	e := newEnv(t)
	e.quiet.Store(weekdayHours(true))
	e.setNow(mondayEarly)
	cs := e.session(e.tokA, true)
	wantErr(t, e.call(cs, "send_message", map[string]any{"chat": chatX, "text": "hi"}), "not permitted")
	ro := e.session(e.tokRO, true)
	wantErr(t, e.call(ro, "send_message", map[string]any{"chat": chatA1, "text": "hi"}), "read-only")
	if l, _ := e.db.ListQueue(context.Background()); len(l) != 0 {
		t.Fatal("queued a refused send")
	}
}

func TestQuiet_HelloReportsState(t *testing.T) {
	e := newEnv(t)
	e.quiet.Store(weekdayHours(true))
	e.setNow(mondayEarly)
	cs := e.session(e.tokA, false)
	var out helloOut
	decode(t, e.call(cs, "hello", map[string]any{"client": "c", "purpose": "p"}), &out)
	q := out.QuietHours
	if !q.Enabled || q.Open || !q.Queue || q.Until == nil || !q.Until.Equal(monday0900) {
		t.Fatalf("%+v", q)
	}
	found := false
	for _, f := range out.Features {
		found = found || f == "quiet_hours"
	}
	if !found {
		t.Fatal(out.Features)
	}
	// Off: still reported, not as a feature.
	e.quiet.Store(nil)
	cs2 := e.session(e.tokA, false)
	out = helloOut{}
	decode(t, e.call(cs2, "hello", map[string]any{"client": "c", "purpose": "p"}), &out)
	if out.QuietHours.Enabled || !out.QuietHours.Open || len(out.Features) != 0 {
		t.Fatalf("%+v", out)
	}
}

func TestQuiet_QueueAndRelease(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.saveMsg("Q1", chatA1, "x", nil)
	e.quiet.Store(weekdayHours(true))
	e.setNow(mondayEarly)
	cs := e.session(e.tokA, true)
	var sent sentOut
	decode(t, e.call(cs, "send_message", map[string]any{"chat": chatA1, "text": "secret-queued-text", "reply_to": "Q1"}), &sent)
	if !sent.Queued || sent.QueueID == "" || sent.SendsAt == nil || !sent.SendsAt.Equal(monday0900) || sent.MessageID != "" {
		t.Fatalf("%+v", sent)
	}
	var act actOut
	decode(t, e.call(cs, "send_reaction", map[string]any{"message_id": "Q1", "emoji": "👍"}), &act)
	if !act.Queued || !act.OK {
		t.Fatalf("%+v", act)
	}
	decode(t, e.call(cs, "mark_read", map[string]any{"message_id": "Q1"}), &act)
	decode(t, e.call(cs, "send_media", map[string]any{"chat": chatA1, "data_base64": base64.StdEncoding.EncodeToString(pngBytes), "caption": "cap"}), &sent)
	if l, _ := e.db.ListQueue(ctx); len(l) != 4 {
		t.Fatalf("queue %d", len(l))
	}
	if e.queued.Load() == 0 {
		t.Fatal("OnQueue not called")
	}
	// Still closed: nothing goes out.
	e.srvInt.ProcessQueue(ctx)
	if e.snd.count() != 0 {
		t.Fatal("sent while closed")
	}
	e.setNow(monday0900)
	e.srvInt.ProcessQueue(ctx)
	sends := e.snd.sends()
	if len(sends) != 4 || sends[0].Op != "text" || sends[0].Text != "secret-queued-text" || sends[0].ReplyTo != "Q1" ||
		sends[1].Op != "reaction" || sends[2].Op != "read" || sends[3].Op != "media" || sends[3].Caption != "cap" {
		t.Fatalf("%+v", sends)
	}
	if l, _ := e.db.ListQueue(ctx); len(l) != 0 {
		t.Fatal("still queued")
	}
	n := 0
	for _, a := range e.audit("agent-a") {
		if strings.Contains(a.Detail, "secret-queued-text") {
			t.Fatalf("content in audit: %+v", a)
		}
		if a.Action == "queue.sent" {
			n++
		}
	}
	if n != 4 {
		t.Fatalf("queue.sent rows %d", n)
	}
	if e.lastAudit("agent-a", "queue.add").Result != "queued" {
		t.Fatal("queue.add")
	}
}

func TestQuiet_ReleaseRechecks(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.quiet.Store(weekdayHours(true))
	e.setNow(mondayEarly)
	cs := e.session(e.tokA, true)
	csB := e.session(e.tokB, true)
	e.call(cs, "send_message", map[string]any{"chat": chatA1, "text": "one"})
	e.call(csB, "send_message", map[string]any{"chat": chatB1, "text": "two"})
	// Agent B is revoked and the kill switch goes on before sending opens.
	if err := e.db.RevokeAgent(ctx, e.agentB.ID); err != nil {
		t.Fatal(err)
	}
	e.lim.SetKill(true)
	e.setNow(monday0900)
	e.srvInt.ProcessQueue(ctx)
	if e.snd.count() != 0 {
		t.Fatalf("sent: %+v", e.snd.all())
	}
	if a := e.lastAudit("agent-a", "queue.fail"); !strings.Contains(a.Detail, "kill switch") {
		t.Fatalf("%+v", a)
	}
	if a := e.lastAudit("agent-b", "queue.fail"); !strings.Contains(a.Detail, "revoked") {
		t.Fatalf("%+v", a)
	}
}

func TestQuiet_ReleaseRespectsRateLimit(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.quiet.Store(weekdayHours(true))
	e.setNow(mondayEarly)
	cs := e.session(e.tokA, true)
	for i := 0; i < 8; i++ {
		e.call(cs, "send_message", map[string]any{"chat": chatA1, "text": "x"})
	}
	e.setNow(monday0900)
	e.srvInt.ProcessQueue(ctx)
	if n := len(e.snd.sends()); n != 6 { // 6 per minute per agent
		t.Fatalf("sent %d", n)
	}
	if l, _ := e.db.ListQueue(ctx); len(l) != 2 {
		t.Fatalf("left %d", len(l))
	}
}

func TestQuiet_ExpiryAndRecovery(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.quiet.Store(weekdayHours(true))
	e.setNow(mondayEarly)
	cs := e.session(e.tokA, true)
	var a, b sentOut
	decode(t, e.call(cs, "send_message", map[string]any{"chat": chatA1, "text": "x"}), &a)
	decode(t, e.call(cs, "send_message", map[string]any{"chat": chatA1, "text": "y"}), &b)
	// b was being sent when the process stopped: never sent again.
	if ok, _ := e.db.ClaimSend(ctx, b.QueueID, mondayEarly); !ok {
		t.Fatal("claim")
	}
	// Still closed after the queue TTL (Saturday 08:00 + 72h is outside the hours, too).
	e.setNow(mondayEarly.Add(QueueTTL + time.Minute))
	e.quiet.Store(func() *quiet.Config { c := weekdayHours(true); c.Days[3] = nil; return c }())
	runCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { e.srvInt.RunQueue(runCtx); close(done) }()
	deadline := time.Now().Add(5 * time.Second)
	for {
		var st string
		e.db.R.QueryRow(`SELECT status FROM send_queue WHERE id=?`, a.QueueID).Scan(&st)
		if st == store.QueueExpired {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("not expired: %s", st)
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	<-done
	if e.lastAudit("agent-a", "queue.expire").Result != "expired" {
		t.Fatal("expire audit")
	}
	if fa := e.lastAudit("agent-a", "queue.fail"); !strings.Contains(fa.Detail, "interrupted") {
		t.Fatalf("%+v", fa)
	}
	if e.snd.count() != 0 {
		t.Fatal("sent")
	}
}
