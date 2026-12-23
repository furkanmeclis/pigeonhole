package mcpserver

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/furkanmeclis/pigeonhole/sidecar/internal/model"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// The owner edits an agent's projects (control API: store.SetAgentProjects, then
// Hub.CloseAgentExcept). An open session sees the new set on its next call, and a monitor on
// a project the agent lost ends without handing out that project's events.
func TestMCP_ProjectsEditedMidSession(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.saveMsg("A1", chatA1, "alpha", nil)
	cs := e.session(e.tokA, true)
	var om struct {
		MonitorID string `json:"monitor_id"`
	}
	decode(t, e.call(cs, "open_monitor", map[string]any{"project_id": e.p1.ID}), &om)
	wantErr(t, e.call(cs, "get_history", map[string]any{"project_id": e.p2.ID, "chat": chatB1}), "not permitted")

	done := make(chan *mcp.CallToolResult, 1)
	go func() {
		r, _ := e.callErr(cs, "wait_for_messages", map[string]any{"monitor_id": om.MonitorID, "timeout_s": 10})
		done <- r
	}()
	time.Sleep(150 * time.Millisecond)
	if _, err := e.db.SetAgentProjects(ctx, e.agentA.ID, []string{e.p2.ID}); err != nil {
		t.Fatal(err)
	}
	e.hub.CloseAgentExcept(e.agentA.ID, []string{e.p2.ID})
	e.hub.Publish(model.Event{ID: "SECRET2", Chat: chatA1, Sender: chatA1, Type: "text", Text: "leak", TS: time.Now()}, []string{e.p1.ID})
	select {
	case r := <-done:
		if r == nil {
			t.Fatal("transport error")
		}
		wantErr(t, r, "owner removed this agent's access to project")
		if strings.Contains(text(r), "SECRET2") {
			t.Fatal("event delivered after the project was taken away")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("wait did not end")
	}
	// Waiting on the closed monitor again says why, and does not suggest reopening it.
	r := e.call(cs, "wait_for_messages", map[string]any{"monitor_id": om.MonitorID, "timeout_s": 1})
	wantErr(t, r, "Do not reopen it.")
	if strings.Contains(text(r), "open_monitor") || !strings.Contains(text(r), e.p1.ID) {
		t.Fatalf("closed-monitor error: %s", text(r))
	}
	// The same session: the lost project is refused, the new one works.
	wantErr(t, e.call(cs, "get_history", map[string]any{"project_id": e.p1.ID, "chat": chatA1}), "not permitted")
	if r := e.call(cs, "get_history", map[string]any{"project_id": e.p2.ID, "chat": chatB1}); r.IsError {
		t.Fatalf("new project refused: %s", text(r))
	}
	if r := e.call(cs, "open_monitor", map[string]any{"project_id": e.p1.ID}); !r.IsError {
		t.Fatal("monitor opened on a lost project")
	}
}

// A pending wait re-checks the grant between short slices. A monitor closed between two of them
// must be reported like one closed during a slice, not as expired (which suggests reopening it).
func TestMCP_ProjectRemovedBetweenWaitSlices(t *testing.T) {
	e := newEnv(t)
	e.srvInt.d.RevokePoll = time.Microsecond // almost all the time is spent between slices
	cs := e.session(e.tokA, true)
	for range 10 {
		if _, err := e.db.SetAgentProjects(context.Background(), e.agentA.ID, []string{e.p1.ID}); err != nil {
			t.Fatal(err)
		}
		o := e.open(cs, map[string]any{"project_id": e.p1.ID})
		done := make(chan *mcp.CallToolResult, 1)
		go func() {
			r, _ := e.callErr(cs, "wait_for_messages", map[string]any{"monitor_id": o.MonitorID, "timeout_s": 10})
			done <- r
		}()
		time.Sleep(30 * time.Millisecond)
		if _, err := e.db.SetAgentProjects(context.Background(), e.agentA.ID, []string{e.p2.ID}); err != nil {
			t.Fatal(err)
		}
		e.hub.CloseAgentExcept(e.agentA.ID, []string{e.p2.ID})
		r := <-done
		if r == nil {
			t.Fatal("transport error")
		}
		wantErr(t, r, "Do not reopen it.")
	}
}
