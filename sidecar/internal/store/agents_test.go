package store

import (
	"strings"
	"testing"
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
