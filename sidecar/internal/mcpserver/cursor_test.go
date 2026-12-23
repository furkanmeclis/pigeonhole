package mcpserver

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/furkanmeclis/pigeonhole/sidecar/internal/model"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/monitor"
)

// arrive stores a message and publishes it, as the ingest pipeline does for a live one.
func (e *env) arrive(id, typ string, ts time.Time) {
	e.t.Helper()
	ev := model.Event{ID: id, Chat: chatA1, Sender: chatA1, TS: ts, Type: typ, Text: id}
	if err := e.db.SaveMessage(context.Background(), ev); err != nil {
		e.t.Fatal(err)
	}
	e.hub.Publish(ev, []string{e.p1.ID})
}

func (e *env) backfill(id string, ts time.Time) {
	e.t.Helper()
	ev := model.Event{ID: id, Chat: chatA1, Sender: chatA1, TS: ts, Type: "text", Text: id, Backfill: true}
	if err := e.db.SaveMessage(context.Background(), ev); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) openSince(cs *mcp.ClientSession, since string) (openOut, string) {
	e.t.Helper()
	args := map[string]any{"project_id": e.p1.ID}
	if since != "" {
		args["since"] = since
	}
	var c struct {
		Cursor string `json:"cursor"`
	}
	r := e.call(cs, "open_monitor", args)
	decode(e.t, r, &c)
	var o openOut
	decode(e.t, r, &o)
	return o, c.Cursor
}

func (e *env) wait(cs *mcp.ClientSession, o openOut) (string, string) {
	e.t.Helper()
	var w waitOut
	decode(e.t, e.call(cs, "wait_for_messages", map[string]any{"monitor_id": o.MonitorID, "timeout_s": 1}), &w)
	return strings.Join(w.ids(), ","), w.Cursor
}

func TestCursor_EditDoesNotMoveItBack(t *testing.T) {
	e := newEnv(t)
	now := time.Now().Truncate(time.Millisecond)
	cs := e.session(e.tokA, true)
	o, _ := e.openSince(cs, "")
	for i := 1; i <= 3; i++ {
		e.arrive(fmt.Sprintf("L%d", i), "text", now.Add(time.Duration(i)*time.Second))
	}
	if ids, cur := e.wait(cs, o); ids != "L1,L2,L3" || cur != "L3" {
		t.Fatalf("%s cursor %q", ids, cur)
	}
	e.arrive("L1", "edit", now.Add(time.Minute))
	ids, cur := e.wait(cs, o)
	if ids != "L1" || cur != "L3" {
		t.Fatalf("after edit: %s cursor %q", ids, cur)
	}
	if o, _ = e.openSince(cs, cur); o.Replayed != 0 {
		t.Fatalf("replayed %d", o.Replayed)
	}
	// Also when the edit is the first thing a resumed monitor delivers.
	e.arrive("L1", "edit", now.Add(2*time.Minute))
	if ids, cur := e.wait(cs, o); ids != "L1" || cur != "L3" {
		t.Fatalf("resumed: %s cursor %q", ids, cur)
	}
}

func TestCursor_NeverEmpty(t *testing.T) {
	e := newEnv(t)
	now := time.Now().Truncate(time.Millisecond)
	cs := e.session(e.tokA, true)

	// Nothing stored yet: the cursor replays whatever arrives later, but not a backfill.
	o, start := e.openSince(cs, "")
	if start == "" {
		t.Fatal("empty cursor on open")
	}
	if ids, cur := e.wait(cs, o); ids != "" || cur != start {
		t.Fatalf("%s cursor %q", ids, cur)
	}
	e.backfill("H1", now.Add(-time.Hour))
	e.arrive("L1", "text", now)
	e.arrive("L2", "text", now.Add(time.Second))
	o, cur := e.openSince(cs, start)
	if cur != start { // the replay is queued, not delivered: a lost reply must not lose it
		t.Fatalf("cursor before delivery %q", cur)
	}
	if ids, cur := e.wait(cs, o); ids != "L1,L2" || cur != "L2" {
		t.Fatalf("from start: %s cursor %q", ids, cur)
	}

	// Nothing after since, no since, and a time: the newest stored message.
	for _, since := range []string{"L2", "", now.Add(time.Hour).Format(time.RFC3339)} {
		o, cur := e.openSince(cs, since)
		if cur != "L2" {
			t.Fatalf("since %q: open cursor %q", since, cur)
		}
		if ids, cur := e.wait(cs, o); ids != "" || cur != "L2" {
			t.Fatalf("since %q: %s cursor %q", since, ids, cur)
		}
	}
}

func TestCursor_BackfillDoesNotHideNewMessages(t *testing.T) {
	e := newEnv(t)
	now := time.Now().Truncate(time.Millisecond)
	e.arrive("L0", "text", now)
	e.arrive("L1", "text", now.Add(time.Second))
	for i := 0; i < monitor.ReplayCap+5; i++ {
		e.backfill(fmt.Sprintf("H%d", i), now.Add(-time.Hour))
	}
	cs := e.session(e.tokA, true)
	o, _ := e.openSince(cs, "L0")
	if o.Replayed != 1 || o.Truncated {
		t.Fatalf("%+v", o)
	}
	ids, cur := e.wait(cs, o)
	if ids != "L1" {
		t.Fatalf("replayed %s", ids)
	}
	e.arrive("L2", "text", now.Add(2*time.Second))
	o, _ = e.openSince(cs, cur)
	if ids, _ := e.wait(cs, o); ids != "L2" {
		t.Fatalf("resumed from %q: %s", cur, ids)
	}
}

func TestGetHistory_SaysWhenNothingOlderIsStored(t *testing.T) {
	e := newEnv(t)
	now := time.Now()
	cs := e.session(e.tokA, true)
	get := func(args map[string]any) (n int, end bool, hint string) {
		t.Helper()
		args["project_id"], args["chat"] = e.p1.ID, chatA1
		var out struct {
			Events        []model.Event `json:"events"`
			NoOlderStored bool          `json:"no_older_stored"`
			Hint          string        `json:"hint"`
		}
		decode(t, e.call(cs, "get_history", args), &out)
		return len(out.Events), out.NoOlderStored, out.Hint
	}
	if n, end, hint := get(map[string]any{}); n != 0 || !end || !strings.Contains(hint, "fetch_history") {
		t.Fatalf("nothing stored: %d %v %q", n, end, hint)
	}
	for i := 0; i < 5; i++ {
		e.saveAt(fmt.Sprintf("D%d", i), chatA1, now.Add(-time.Duration(i)*24*time.Hour-time.Hour), false)
	}
	for _, tc := range []struct {
		args map[string]any
		n    int
		end  bool
	}{
		{map[string]any{}, 5, true},
		{map[string]any{"limit": 3}, 3, false},
		{map[string]any{"days": 7}, 5, true},
		{map[string]any{"days": 7, "limit": 3}, 3, false},
		{map[string]any{"days": 2}, 2, false}, // the period is fully covered
		{map[string]any{"before": now.Add(-10 * 24 * time.Hour).Format(time.RFC3339)}, 0, true},
	} {
		n, end, hint := get(tc.args)
		if n != tc.n || end != tc.end || (hint != "") != tc.end {
			t.Fatalf("%v: %d %v %q", tc.args, n, end, hint)
		}
	}
	// No hint when a fetch cannot reach further back, or is not available.
	e.saveAt("OLD", chatA1, now.Add(-31*24*time.Hour), false)
	if n, end, hint := get(map[string]any{}); n != 6 || !end || hint != "" {
		t.Fatalf("old: %d %v %q", n, end, hint)
	}
}
