package control

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/furkanmeclis/pigeonhole/sidecar/internal/store"
)

func (e *apiEnv) runExpiry(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { e.api.RunExpiry(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
}

func waitRevoked(t *testing.T, db *store.DB, id string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, err := db.AgentByID(context.Background(), id); errors.Is(err, store.ErrRevoked) {
			var revoked any
			db.R.QueryRow(`SELECT revoked_at FROM agents WHERE id=?`, id).Scan(&revoked)
			if revoked != nil {
				return
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("agent not revoked")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestExpiry_AtStartup(t *testing.T) {
	e := newAPIEnv(t)
	ctx := context.Background()
	p, _ := e.db.CreateProject(ctx, "P", "")
	ag, _, _ := e.db.CreateAgent(ctx, "old", true, []string{p.ID})
	past := time.Now().Add(-time.Hour)
	if err := e.db.SetAgentExpiry(ctx, ag.ID, &past); err != nil {
		t.Fatal(err)
	}
	mid := e.hub.Open(ag.ID, p.ID)
	e.runExpiry(t)
	waitRevoked(t, e.db, ag.ID)
	for _, m := range e.hub.Active() {
		if m.ID == mid {
			t.Fatal("monitor still open")
		}
	}
	waitAudit(t, e, "agent.expire", ag.ID)
}

func TestExpiry_AtRuntimeAndChange(t *testing.T) {
	e := newAPIEnv(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	lines := (&extEnv{apiEnv: e}).events(ctx)
	p, _ := e.db.CreateProject(ctx, "P", "")
	e.runExpiry(t)
	// A long limit, then shortened: the loop picks up the change.
	var out struct {
		Agent agentJSON `json:"agent"`
		Token string    `json:"token"`
	}
	long := time.Now().Add(48 * time.Hour).UTC().Format(time.RFC3339)
	e.ok("POST", "/api/agents", map[string]any{"name": "temp", "project_ids": []string{p.ID}, "expires_at": long}, &out)
	if out.Agent.ExpiresAt == nil {
		t.Fatalf("%+v", out.Agent)
	}
	if a := e.lastAudit("agent.create"); !strings.Contains(a.Detail, "expires_at=") || strings.Contains(a.Detail, "expires_at=none") {
		t.Fatalf("%+v", a)
	}
	soon := time.Now().Add(300 * time.Millisecond)
	var aj agentJSON
	e.ok("PUT", "/api/agents/"+out.Agent.ID+"/expiry", map[string]any{"expires_at": soon}, &aj)
	if aj.ExpiresAt == nil || e.lastAudit("agent.expiry").Target != out.Agent.ID {
		t.Fatal("expiry not set")
	}
	if _, err := e.db.AgentByToken(ctx, out.Token); err != nil {
		t.Fatal("token refused before the limit")
	}
	waitRevoked(t, e.db, out.Agent.ID)
	if _, err := e.db.AgentByToken(ctx, out.Token); !errors.Is(err, store.ErrRevoked) {
		t.Fatalf("token after expiry: %v", err)
	}
	waitAudit(t, e, "agent.expire", out.Agent.ID)
	waitFor(t, lines, "event: agents")
	// An expired agent's limit cannot be changed any more.
	if code, _ := e.req("PUT", "/api/agents/"+out.Agent.ID+"/expiry", map[string]any{"expires_at": nil}, nil); code != 404 {
		t.Fatalf("%d", code)
	}
}

func TestExpiry_Validation(t *testing.T) {
	e := newAPIEnv(t)
	ctx := context.Background()
	p, _ := e.db.CreateProject(ctx, "P", "")
	for _, at := range []string{time.Now().Add(-time.Minute).Format(time.RFC3339), time.Now().Add(400 * 24 * time.Hour).Format(time.RFC3339), "tomorrow"} {
		if code, b := e.req("POST", "/api/agents", map[string]any{"name": "x", "project_ids": []string{p.ID}, "expires_at": at}, nil); code != 400 {
			t.Fatalf("%s: %d %s", at, code, b)
		}
	}
	// No limit, then a limit removed again.
	var out struct {
		Agent agentJSON `json:"agent"`
	}
	e.ok("POST", "/api/agents", map[string]any{"name": "x", "project_ids": []string{p.ID}}, &out)
	if out.Agent.ExpiresAt != nil {
		t.Fatal("limit without asking")
	}
	var aj agentJSON
	e.ok("PUT", "/api/agents/"+out.Agent.ID+"/expiry", map[string]any{"expires_at": time.Now().Add(time.Hour)}, &aj)
	e.ok("PUT", "/api/agents/"+out.Agent.ID+"/expiry", map[string]any{"expires_at": nil}, &aj)
	if aj.ExpiresAt != nil || !strings.Contains(e.lastAudit("agent.expiry").Detail, "expires_at=none") {
		t.Fatalf("%+v", aj)
	}
}

func waitAudit(t *testing.T, e *apiEnv, action, target string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		es, _ := e.db.ListAudit(context.Background(), store.AuditFilter{Action: action})
		for _, a := range es {
			if a.Target == target {
				return
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("no %s audit for %s", action, target)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestExpiry_ApproveWithLimit(t *testing.T) {
	e := newAPIEnv(t)
	ctx := context.Background()
	pr, _ := e.db.CreateProject(ctx, "P", "")
	e.deviceRequest("Claude Desktop")
	var list []connectReqJSON
	e.ok("GET", "/api/connect-requests", nil, &list)
	id := list[0].ID
	past := time.Now().Add(-time.Minute)
	if code, _ := e.req("POST", "/api/connect-requests/"+id+"/approve", map[string]any{"name": "d", "project_ids": []string{pr.ID}, "expires_at": past}, nil); code != 400 {
		t.Fatalf("past limit accepted: %d", code)
	}
	at := time.Now().Add(8 * time.Hour).Truncate(time.Second)
	var out struct {
		Agent agentJSON `json:"agent"`
	}
	e.ok("POST", "/api/connect-requests/"+id+"/approve", map[string]any{"name": "d", "project_ids": []string{pr.ID}, "expires_at": at}, &out)
	if out.Agent.ExpiresAt == nil || !out.Agent.ExpiresAt.Equal(at) {
		t.Fatalf("%+v", out.Agent)
	}
	ag, err := e.db.AgentByID(ctx, out.Agent.ID)
	if err != nil || ag.ExpiresAt == nil || !ag.ExpiresAt.Equal(at) {
		t.Fatalf("%+v %v", ag, err)
	}
	if a := e.lastAudit("connect.approve"); !strings.Contains(a.Detail, "expires_at="+at.UTC().Format(time.RFC3339)) {
		t.Fatalf("%+v", a)
	}
}
