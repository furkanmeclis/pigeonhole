package store

import (
	"errors"
	"sort"
	"strings"
	"testing"
	"time"
)

func TestAgentToken_HashOnly(t *testing.T) {
	db, p := openTemp(t)
	pr := mkProject(t, db, "A")
	ag, tok, err := db.CreateAgent(ctx, "claude", true, []string{pr.ID})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(tok, "wag_") || len(tok) != 4+43 {
		t.Fatalf("token format: %q", tok)
	}
	var hash string
	if err := db.W.QueryRow(`SELECT token_hash FROM agents WHERE id=?`, ag.ID).Scan(&hash); err != nil {
		t.Fatal(err)
	}
	if hash == "" || strings.Contains(hash, tok) || hash == tok {
		t.Fatalf("hash=%q", hash)
	}
	db.W.Exec(`PRAGMA wal_checkpoint(TRUNCATE)`)
	b := readFile(t, p)
	if strings.Contains(string(b), tok) {
		t.Fatal("plain token found in DB file")
	}
	got, err := db.AgentByToken(ctx, tok)
	if err != nil || got.ID != ag.ID || !got.CanWrite || len(got.ProjectIDs) != 1 || got.ProjectIDs[0] != pr.ID {
		t.Fatalf("got=%+v err=%v", got, err)
	}
}

func TestAgentByToken_Unknown(t *testing.T) {
	db, _ := openTemp(t)
	if _, err := db.AgentByToken(ctx, "wag_nope"); err != ErrNotFound {
		t.Fatalf("want ErrNotFound got %v", err)
	}
}

func TestAgentByToken_Revoked(t *testing.T) {
	db, _ := openTemp(t)
	ag, tok, err := db.CreateAgent(ctx, "x", false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.RevokeAgent(ctx, ag.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.AgentByToken(ctx, tok); err != ErrRevoked {
		t.Fatalf("want ErrRevoked got %v", err)
	}
	if err := db.RevokeAgent(ctx, "missing"); err != ErrNotFound {
		t.Fatalf("want ErrNotFound got %v", err)
	}
}

func TestCreateAgent_BadProject(t *testing.T) {
	db, _ := openTemp(t)
	if _, _, err := db.CreateAgent(ctx, "x", false, []string{"missing"}); err == nil {
		t.Fatal("unknown project must fail")
	}
	var n int
	db.W.QueryRow(`SELECT COUNT(*) FROM agents`).Scan(&n)
	if n != 0 {
		t.Fatal("agent must not persist on failed create")
	}
}

func TestSetAgentProjects(t *testing.T) {
	db, _ := openTemp(t)
	a, b, c := mkProject(t, db, "A"), mkProject(t, db, "B"), mkProject(t, db, "C")
	ag, tok, err := db.CreateAgent(ctx, "x", false, []string{a.ID, b.ID})
	if err != nil {
		t.Fatal(err)
	}
	old, err := db.SetAgentProjects(ctx, ag.ID, []string{c.ID, b.ID, c.ID})
	if err != nil {
		t.Fatal(err)
	}
	if want := sortedIDs(a.ID, b.ID); strings.Join(old, ",") != strings.Join(want, ",") {
		t.Fatalf("old %v want %v", old, want)
	}
	got, err := db.AgentByToken(ctx, tok)
	if err != nil {
		t.Fatal(err)
	}
	if want := sortedIDs(b.ID, c.ID); strings.Join(got.ProjectIDs, ",") != strings.Join(want, ",") {
		t.Fatalf("now %v want %v", got.ProjectIDs, want)
	}
	if _, err := db.SetAgentProjects(ctx, "missing", []string{a.ID}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing: %v", err)
	}
	past := time.Now().Add(-time.Second)
	if err := db.SetAgentExpiry(ctx, ag.ID, &past); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SetAgentProjects(ctx, ag.ID, []string{a.ID}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expired: %v", err)
	}
}

func sortedIDs(ids ...string) []string {
	sort.Strings(ids)
	return ids
}
