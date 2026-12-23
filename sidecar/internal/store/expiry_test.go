package store

import (
	"errors"
	"testing"
	"time"
)

func TestAgentExpiry_TokensRefusedOnceExpired(t *testing.T) {
	db, _ := openTemp(t)
	pr := mkProject(t, db, "A")
	manual, tok, err := db.CreateAgent(ctx, "manual", true, []string{pr.ID})
	if err != nil {
		t.Fatal(err)
	}
	linked, err := db.CreateLinkedAgent(ctx, "linked", false, []string{pr.ID}, AuthOAuth, "client")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	tp, err := db.IssueTokens(ctx, linked.ID, "cid", now, time.Hour, 24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	soon := now.Add(time.Hour)
	for _, id := range []string{manual.ID, linked.ID} {
		if err := db.SetAgentExpiry(ctx, id, &soon); err != nil {
			t.Fatal(err)
		}
	}
	got, err := db.AgentByToken(ctx, tok)
	if err != nil || got.ExpiresAt == nil || !got.ExpiresAt.Equal(fromMS(ms(soon))) {
		t.Fatalf("before expiry: %+v %v", got, err)
	}
	if _, err := db.AgentByToken(ctx, tp.Access); err != nil {
		t.Fatal(err)
	}
	// The limit passes before any timer revoked the agents: every credential is refused.
	past := now.Add(-time.Second)
	for _, id := range []string{manual.ID, linked.ID} {
		if err := db.SetAgentExpiry(ctx, id, &past); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.AgentByToken(ctx, tok); !errors.Is(err, ErrRevoked) {
		t.Fatalf("manual token: %v", err)
	}
	if _, err := db.AgentByToken(ctx, tp.Access); !errors.Is(err, ErrRevoked) {
		t.Fatalf("access token: %v", err)
	}
	if _, err := db.AgentByID(ctx, linked.ID); !errors.Is(err, ErrRevoked) {
		t.Fatalf("by id: %v", err)
	}
	if _, err := db.RotateRefresh(ctx, tp.Refresh, "cid", now, time.Hour, 24*time.Hour); !errors.Is(err, ErrNotFound) {
		t.Fatalf("refresh: %v", err)
	}
}

func TestAgentExpiry_ExpireAgents(t *testing.T) {
	db, _ := openTemp(t)
	pr := mkProject(t, db, "A")
	a, _, _ := db.CreateAgent(ctx, "a", true, []string{pr.ID})
	b, _, _ := db.CreateAgent(ctx, "b", true, []string{pr.ID})
	c, _, _ := db.CreateAgent(ctx, "c", true, []string{pr.ID})
	linked, _ := db.CreateLinkedAgent(ctx, "l", false, []string{pr.ID}, AuthDevice, "")
	now := time.UnixMilli(1_800_000_000_000)
	tp, _ := db.IssueTokens(ctx, linked.ID, "", time.Now(), time.Hour, time.Hour)
	at := func(d time.Duration) *time.Time { x := now.Add(d); return &x }
	db.SetAgentExpiry(ctx, a.ID, at(-time.Minute))
	db.SetAgentExpiry(ctx, b.ID, at(time.Hour))
	db.SetAgentExpiry(ctx, linked.ID, at(-time.Hour))
	if next, ok, err := db.NextAgentExpiry(ctx); err != nil || !ok || !next.Equal(*at(-time.Hour)) {
		t.Fatal(next, ok, err)
	}
	exp, err := db.ExpireAgents(ctx, now)
	if err != nil || len(exp) != 2 {
		t.Fatal(exp, err)
	}
	var n int
	db.R.QueryRow(`SELECT COUNT(*) FROM oauth_tokens WHERE agent_id=?`, linked.ID).Scan(&n)
	if n != 0 {
		t.Fatal("tokens of an expired agent kept")
	}
	if _, err := db.AgentByToken(ctx, tp.Access); err == nil {
		t.Fatal("access token works")
	}
	// Idempotent; b and c are untouched.
	if exp, _ := db.ExpireAgents(ctx, now); len(exp) != 0 {
		t.Fatal(exp)
	}
	if next, ok, _ := db.NextAgentExpiry(ctx); !ok || !next.Equal(*at(time.Hour)) {
		t.Fatal(next)
	}
	// Remove the limit; a revoked agent's limit cannot change.
	if err := db.SetAgentExpiry(ctx, b.ID, nil); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := db.NextAgentExpiry(ctx); ok {
		t.Fatal("no limit left")
	}
	if err := db.SetAgentExpiry(ctx, a.ID, at(time.Hour)); !errors.Is(err, ErrNotFound) {
		t.Fatalf("revoked: %v", err)
	}
	list, _ := db.ListAgents(ctx)
	for _, ag := range list {
		if ag.ID == a.ID && (ag.RevokedAt == nil || ag.ExpiresAt == nil) {
			t.Fatalf("%+v", ag)
		}
		if ag.ID == c.ID && ag.ExpiresAt != nil {
			t.Fatalf("%+v", ag)
		}
	}
}
