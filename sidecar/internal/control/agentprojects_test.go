package control

import (
	"context"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/furkanmeclis/pigeonhole/sidecar/internal/store"
)

func TestAgentProjects_Replace(t *testing.T) {
	e := newAPIEnv(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	lines := (&extEnv{apiEnv: e}).events(ctx)
	p1, _ := e.db.CreateProject(ctx, "P1", "")
	p2, _ := e.db.CreateProject(ctx, "P2", "")
	p3, _ := e.db.CreateProject(ctx, "P3", "")
	ag, tok, err := e.db.CreateAgent(ctx, "a", false, []string{p1.ID, p2.ID})
	if err != nil {
		t.Fatal(err)
	}
	m1 := e.hub.Open(ag.ID, p1.ID)
	m2 := e.hub.Open(ag.ID, p2.ID)
	other, _, _ := e.db.CreateAgent(ctx, "b", false, []string{p1.ID})
	mOther := e.hub.Open(other.ID, p1.ID)

	var aj agentJSON
	e.ok("PUT", "/api/agents/"+ag.ID+"/projects", map[string]any{"project_ids": []string{p3.ID, p2.ID, p3.ID}}, &aj)
	want := []string{p2.ID, p3.ID}
	sort.Strings(want)
	if !slices.Equal(aj.ProjectIDs, want) {
		t.Fatalf("projects %v, want %v", aj.ProjectIDs, want)
	}
	// Existing tokens see the new set at once.
	got, err := e.db.AgentByToken(ctx, tok)
	if err != nil || !slices.Equal(got.ProjectIDs, want) {
		t.Fatalf("token agent %+v %v", got, err)
	}
	// The monitor on the project it lost is closed; the others stay.
	open := map[string]bool{}
	for _, m := range e.hub.Active() {
		open[m.ID] = true
	}
	if open[m1] || !open[m2] || !open[mOther] {
		t.Fatalf("monitors %v (m1=%s m2=%s other=%s)", open, m1, m2, mOther)
	}
	a := e.lastAudit("agent.projects")
	old := []string{p1.ID, p2.ID}
	sort.Strings(old)
	if a.Target != ag.ID || a.Detail != "old="+strings.Join(old, ",")+" new="+strings.Join(want, ",") {
		t.Fatalf("audit %+v", a)
	}
	waitFor(t, lines, "event: agents")

	// The same set again changes nothing and writes no audit row.
	e.ok("PUT", "/api/agents/"+ag.ID+"/projects", map[string]any{"project_ids": want}, &aj)
	es, _ := e.db.ListAudit(ctx, store.AuditFilter{Action: "agent.projects"})
	if len(es) != 1 {
		t.Fatalf("audit rows %d", len(es))
	}
}

func TestAgentProjects_Validation(t *testing.T) {
	e := newAPIEnv(t)
	ctx := context.Background()
	p1, _ := e.db.CreateProject(ctx, "P1", "")
	arch, _ := e.db.CreateProject(ctx, "Old", "")
	if err := e.db.ArchiveProject(ctx, arch.ID); err != nil {
		t.Fatal(err)
	}
	ag, _, _ := e.db.CreateAgent(ctx, "a", false, []string{p1.ID})
	path := "/api/agents/" + ag.ID + "/projects"
	for _, body := range []any{
		map[string]any{"project_ids": []string{}},
		map[string]any{},
		map[string]any{"project_ids": []string{"nope"}},
		map[string]any{"project_ids": []string{p1.ID, arch.ID}},
		map[string]any{"project_ids": "all"},
	} {
		if code, b := e.req("PUT", path, body, nil); code != 400 {
			t.Fatalf("%v: %d %s", body, code, b)
		}
	}
	if code, _ := e.req("PUT", "/api/agents/missing/projects", map[string]any{"project_ids": []string{p1.ID}}, nil); code != 404 {
		t.Fatalf("unknown agent: %d", code)
	}
	if err := e.db.RevokeAgent(ctx, ag.ID); err != nil {
		t.Fatal(err)
	}
	if code, _ := e.req("PUT", path, map[string]any{"project_ids": []string{p1.ID}}, nil); code != 404 {
		t.Fatalf("revoked agent: %d", code)
	}
	if es, _ := e.db.ListAudit(ctx, store.AuditFilter{Action: "agent.projects"}); len(es) != 0 {
		t.Fatalf("audit on failure: %+v", es)
	}
}
