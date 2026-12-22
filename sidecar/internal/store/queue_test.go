package store

import (
	"errors"
	"testing"
	"time"
)

func TestSendQueue_Lifecycle(t *testing.T) {
	db, _ := openTemp(t)
	pr := mkProject(t, db, "A")
	ag, _, err := db.CreateAgent(ctx, "bot", true, []string{pr.ID})
	if err != nil {
		t.Fatal(err)
	}
	now := time.UnixMilli(1_800_000_000_000)
	q, err := db.QueueSend(ctx, QueuedSend{AgentID: ag.ID, Tool: "send_message", Chat: "1@s.whatsapp.net",
		Payload: []byte(`{"text":"secret"}`), CreatedAt: now, ExpiresAt: now.Add(time.Hour)}, 2, 10)
	if err != nil || q.ID == "" {
		t.Fatal(q, err)
	}
	if _, err := db.QueueSend(ctx, QueuedSend{AgentID: ag.ID, Tool: "mark_read", Chat: "1@s.whatsapp.net", Payload: []byte(`{}`),
		CreatedAt: now.Add(time.Second), ExpiresAt: now.Add(time.Hour)}, 2, 10); err != nil {
		t.Fatal(err)
	}
	if _, err := db.QueueSend(ctx, QueuedSend{AgentID: ag.ID, Tool: "mark_read", Chat: "x", Payload: []byte(`{}`),
		CreatedAt: now, ExpiresAt: now.Add(time.Hour)}, 2, 10); !errors.Is(err, ErrQueueFull) {
		t.Fatalf("per-agent cap: %v", err)
	}
	list, err := db.ListQueue(ctx)
	if err != nil || len(list) != 2 || list[0].AgentName != "bot" || list[0].Payload != nil || list[0].Size != len(`{"text":"secret"}`) {
		t.Fatalf("%+v %v", list, err)
	}
	pend, _ := db.PendingSends(ctx)
	if len(pend) != 2 || string(pend[0].Payload) != `{"text":"secret"}` || pend[0].ID != q.ID {
		t.Fatalf("%+v", pend)
	}
	// claim is exclusive
	if ok, _ := db.ClaimSend(ctx, q.ID, now); !ok {
		t.Fatal("claim")
	}
	if ok, _ := db.ClaimSend(ctx, q.ID, now); ok {
		t.Fatal("double claim")
	}
	// a claimed send cannot be cancelled; it can be put back
	if _, err := db.CancelSend(ctx, q.ID, now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cancel claimed: %v", err)
	}
	if err := db.UnclaimSend(ctx, q.ID, now); err != nil {
		t.Fatal(err)
	}
	if err := db.FinishSend(ctx, q.ID, QueueSent, "", now); err != nil {
		t.Fatal(err)
	}
	var payload []byte
	var status string
	db.R.QueryRow(`SELECT payload,status FROM send_queue WHERE id=?`, q.ID).Scan(&payload, &status)
	if status != QueueSent || len(payload) != 0 {
		t.Fatalf("finished send keeps content: %q %s", payload, status)
	}
	// cancel the other one
	c, err := db.CancelSend(ctx, pend[1].ID, now)
	if err != nil || c.Tool != "mark_read" || c.AgentName != "bot" {
		t.Fatal(c, err)
	}
	if list, _ := db.ListQueue(ctx); len(list) != 0 {
		t.Fatal("still listed")
	}
}

func TestSendQueue_ExpireAndRecover(t *testing.T) {
	db, _ := openTemp(t)
	pr := mkProject(t, db, "A")
	ag, _, _ := db.CreateAgent(ctx, "bot", true, []string{pr.ID})
	now := time.UnixMilli(1_800_000_000_000)
	a, _ := db.QueueSend(ctx, QueuedSend{AgentID: ag.ID, Tool: "send_message", Chat: "c", Payload: []byte(`{}`), CreatedAt: now, ExpiresAt: now.Add(time.Minute)}, 10, 10)
	b, _ := db.QueueSend(ctx, QueuedSend{AgentID: ag.ID, Tool: "send_message", Chat: "c", Payload: []byte(`{}`), CreatedAt: now, ExpiresAt: now.Add(time.Hour)}, 10, 10)
	exp, err := db.ExpireSends(ctx, now.Add(2*time.Minute))
	if err != nil || len(exp) != 1 || exp[0].ID != a.ID || exp[0].AgentName != "bot" {
		t.Fatal(exp, err)
	}
	db.ClaimSend(ctx, b.ID, now)
	rec, err := db.RecoverSends(ctx, now)
	if err != nil || len(rec) != 1 || rec[0].ID != b.ID {
		t.Fatal(rec, err)
	}
	var status, reason string
	db.R.QueryRow(`SELECT status,reason FROM send_queue WHERE id=?`, b.ID).Scan(&status, &reason)
	if status != QueueFailed || reason != "interrupted" {
		t.Fatal(status, reason)
	}
}
