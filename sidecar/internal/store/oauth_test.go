package store

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestOAuthClient_RoundTrip(t *testing.T) {
	db, _ := openTemp(t)
	c, err := db.CreateOAuthClient(ctx, "Claude Code", []string{"http://127.0.0.1:5555/callback", "http://localhost:5555/callback"})
	if err != nil {
		t.Fatal(err)
	}
	if c.ID == "" || c.Name != "Claude Code" || len(c.RedirectURIs) != 2 {
		t.Fatalf("client=%+v", c)
	}
	got, err := db.OAuthClient(ctx, c.ID)
	if err != nil || got.Name != c.Name || got.RedirectURIs[1] != "http://localhost:5555/callback" {
		t.Fatalf("got=%+v err=%v", got, err)
	}
	if _, err := db.OAuthClient(ctx, "nope"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
}

func TestLinkedAgent_TokensAndRevoke(t *testing.T) {
	db, p := openTemp(t)
	pr := mkProject(t, db, "A")
	ag, err := db.CreateLinkedAgent(ctx, "claude-code", false, []string{pr.ID}, AuthOAuth, "Claude Code")
	if err != nil {
		t.Fatal(err)
	}
	if ag.Auth != AuthOAuth || ag.Client != "Claude Code" {
		t.Fatalf("agent=%+v", ag)
	}
	now := time.Now()
	tok, err := db.IssueTokens(ctx, ag.ID, "client-1", now, time.Hour, 30*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(tok.Access, "pha_") || !strings.HasPrefix(tok.Refresh, "phr_") {
		t.Fatalf("token formats: %q %q", tok.Access, tok.Refresh)
	}
	// Only hashes are stored.
	db.W.Exec(`PRAGMA wal_checkpoint(TRUNCATE)`)
	b := readFile(t, p)
	if strings.Contains(string(b), tok.Access) || strings.Contains(string(b), tok.Refresh) {
		t.Fatal("plain token in DB file")
	}
	got, err := db.AgentByToken(ctx, tok.Access)
	if err != nil || got.ID != ag.ID || len(got.ProjectIDs) != 1 {
		t.Fatalf("access lookup got=%+v err=%v", got, err)
	}
	// A refresh token is not an access token.
	if _, err := db.AgentByToken(ctx, tok.Refresh); !errors.Is(err, ErrNotFound) {
		t.Fatalf("refresh as access: %v", err)
	}
	// Rotation: old refresh dies, new pair works.
	rot, err := db.RotateRefresh(ctx, tok.Refresh, "client-1", now, time.Hour, 30*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if rot.Agent.ID != ag.ID || rot.Refresh == tok.Refresh || rot.Access == tok.Access {
		t.Fatalf("rot=%+v", rot)
	}
	// (Presenting the old refresh token again is reuse: see TestRefreshReuse.)
	// Wrong client cannot use the refresh token (and does not burn it).
	if _, err := db.RotateRefresh(ctx, rot.Refresh, "client-2", now, time.Hour, time.Hour); !errors.Is(err, ErrNotFound) {
		t.Fatalf("wrong client: %v", err)
	}
	// Revoke kills access and refresh immediately.
	if err := db.RevokeAgent(ctx, ag.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.AgentByToken(ctx, rot.Access); err == nil {
		t.Fatal("access token works after revoke")
	}
	if _, err := db.RotateRefresh(ctx, rot.Refresh, "client-1", now, time.Hour, time.Hour); err == nil {
		t.Fatal("refresh works after revoke")
	}
	var n int
	db.R.QueryRow(`SELECT COUNT(*) FROM oauth_tokens WHERE agent_id=?`, ag.ID).Scan(&n)
	if n != 0 {
		t.Fatalf("tokens left after revoke: %d", n)
	}
	// The linked agent has no usable manual token.
	as, _ := db.ListAgents(ctx)
	if len(as) != 1 || as[0].Auth != AuthOAuth || as[0].Client != "Claude Code" {
		t.Fatalf("list=%+v", as)
	}
}

func TestAccessToken_Expiry(t *testing.T) {
	db, _ := openTemp(t)
	pr := mkProject(t, db, "A")
	ag, err := db.CreateLinkedAgent(ctx, "x", false, []string{pr.ID}, AuthDevice, "Claude Desktop")
	if err != nil {
		t.Fatal(err)
	}
	past := time.Now().Add(-2 * time.Hour)
	tok, err := db.IssueTokens(ctx, ag.ID, "", past, time.Hour, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.AgentByToken(ctx, tok.Access); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expired access: %v", err)
	}
	if _, err := db.RotateRefresh(ctx, tok.Refresh, "", time.Now(), time.Hour, time.Hour); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expired refresh: %v", err)
	}
}

func TestManualAgent_AuthKind(t *testing.T) {
	db, _ := openTemp(t)
	pr := mkProject(t, db, "A")
	ag, tok, err := db.CreateAgent(ctx, "m", false, []string{pr.ID})
	if err != nil || ag.Auth != AuthToken {
		t.Fatalf("ag=%+v err=%v", ag, err)
	}
	got, err := db.AgentByToken(ctx, tok)
	if err != nil || got.Auth != AuthToken {
		t.Fatalf("got=%+v err=%v", got, err)
	}
}

// A rotated-away refresh token presented again means it leaked: the whole family (every
// access and refresh token descended from that approval) dies, and the caller learns the agent.
func TestRefreshReuse(t *testing.T) {
	db, _ := openTemp(t)
	pr := mkProject(t, db, "A")
	ag, _ := db.CreateLinkedAgent(ctx, "c", false, []string{pr.ID}, AuthOAuth, "C")
	other, _ := db.CreateLinkedAgent(ctx, "d", false, []string{pr.ID}, AuthOAuth, "D")
	now := time.Now()
	t0, _ := db.IssueTokens(ctx, ag.ID, "cl", now, time.Hour, 24*time.Hour)
	o0, _ := db.IssueTokens(ctx, other.ID, "cl2", now, time.Hour, 24*time.Hour)
	t1, err := db.RotateRefresh(ctx, t0.Refresh, "cl", now, time.Hour, 24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	// Legitimate rotation keeps working along the chain.
	t2, err := db.RotateRefresh(ctx, t1.Refresh, "cl", now, time.Hour, 24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.AgentByToken(ctx, t2.Access); err != nil {
		t.Fatal(err)
	}
	// Replay of t0 (already rotated): reuse, family revoked.
	_, err = db.RotateRefresh(ctx, t0.Refresh, "cl", now, time.Hour, 24*time.Hour)
	var re *RefreshReuseError
	if !errors.As(err, &re) || re.AgentID != ag.ID {
		t.Fatalf("want reuse error, got %v", err)
	}
	if _, err := db.AgentByToken(ctx, t2.Access); err == nil {
		t.Fatal("family access token survived reuse")
	}
	if _, err := db.RotateRefresh(ctx, t2.Refresh, "cl", now, time.Hour, 24*time.Hour); err == nil {
		t.Fatal("family refresh token survived reuse")
	}
	// Other families are untouched.
	if _, err := db.AgentByToken(ctx, o0.Access); err != nil {
		t.Fatalf("other agent hit: %v", err)
	}
	if _, err := db.RotateRefresh(ctx, o0.Refresh, "cl2", now, time.Hour, 24*time.Hour); err != nil {
		t.Fatalf("other family: %v", err)
	}
	// Tombstones last until the original expiry, then a replay is just unknown.
	_, err = db.RotateRefresh(ctx, t1.Refresh, "cl", now.Add(25*time.Hour), time.Hour, 24*time.Hour)
	if !errors.Is(err, ErrNotFound) || errors.As(err, &re) {
		t.Fatalf("expired tombstone: %v", err)
	}
	// Unknown token: plain not found.
	if _, err := db.RotateRefresh(ctx, "phr_nope", "cl", now, time.Hour, time.Hour); !errors.Is(err, ErrNotFound) || errors.As(err, &re) {
		t.Fatalf("unknown: %v", err)
	}
}
