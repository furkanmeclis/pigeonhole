package mcpserver

import (
	"context"
	"encoding/base64"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/furkanmeclis/pigeonhole/sidecar/internal/model"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/monitor"
)

// Tests for the field-test ergonomics (Task 17): one name for a chat, results that say where
// they went, replay with `since`, `include_own` and the wait cursor.

func (e *env) saveAt(id, chat string, ts time.Time, fromMe bool) {
	e.t.Helper()
	ev := model.Event{ID: id, Chat: chat, Sender: chat, FromMe: fromMe, TS: ts, Type: "text", Text: "t-" + id}
	if err := e.db.SaveMessage(context.Background(), ev); err != nil {
		e.t.Fatal(err)
	}
}

type openOut struct {
	MonitorID        string `json:"monitor_id"`
	Replayed         int    `json:"replayed"`
	Truncated        bool   `json:"truncated"`
	OldestReplayedID string `json:"oldest_replayed_id"`
}

type waitOut struct {
	Events []struct {
		ID     string `json:"id"`
		Chat   string `json:"chat"`
		FromMe bool   `json:"from_me"`
	} `json:"events"`
	Dropped int    `json:"dropped"`
	Cursor  string `json:"cursor"`
}

func (w waitOut) ids() []string {
	var out []string
	for _, ev := range w.Events {
		out = append(out, ev.ID)
	}
	return out
}

func TestErgo_ListProjectsUsesChat(t *testing.T) {
	e := newEnv(t)
	cs := e.session(e.tokA, true)
	r := e.call(cs, "list_projects", nil)
	var out struct {
		Projects []struct {
			Members []map[string]any `json:"members"`
		} `json:"projects"`
	}
	decode(t, r, &out)
	if len(out.Projects) != 1 || len(out.Projects[0].Members) != 2 {
		t.Fatalf("projects %+v", out)
	}
	for _, m := range out.Projects[0].Members {
		if _, ok := m["jid"]; ok {
			t.Fatalf("member still has jid: %v", m)
		}
		c, _ := m["chat"].(string)
		if c != chatA1 && c != groupA1 {
			t.Fatalf("member chat %v", m)
		}
	}
	// The chat value works as is in a send.
	r = e.call(cs, "send_message", map[string]any{"chat": groupA1, "text": "hi"})
	if r.IsError {
		t.Fatalf("send: %s", text(r))
	}
}

func TestErgo_ToolDescriptionsHaveExamples(t *testing.T) {
	e := newEnv(t)
	cs := e.session(e.tokA, false)
	res, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tl := range res.Tools {
		if !strings.Contains(tl.Description, "Example: "+tl.Name+" {") {
			t.Errorf("%s: no example call in %q", tl.Name, tl.Description)
		}
	}
	ins := cs.InitializeResult().Instructions
	if !strings.Contains(ins, "Use the `chat` value from list_projects as is.") ||
		!strings.Contains(ins, "list_projects içindeki `chat` değerini olduğu gibi kullanın.") {
		t.Fatalf("instructions: %s", ins)
	}
}

func TestErgo_ResultsCarryChat(t *testing.T) {
	e := newEnv(t)
	e.saveMsg("M1", chatA1, "hi", nil)
	cs := e.session(e.tokA, true)

	var sm struct {
		Chat      string `json:"chat"`
		MessageID string `json:"message_id"`
	}
	decode(t, e.call(cs, "send_message", map[string]any{"chat": "+905321111111", "text": "x", "reply_to": "M1"}), &sm)
	if sm.Chat != chatA1 || sm.MessageID != "SENT1" {
		t.Fatalf("send_message out %+v", sm)
	}
	decode(t, e.call(cs, "send_media", map[string]any{"chat": "905321111111", "data_base64": base64.StdEncoding.EncodeToString(pngBytes)}), &sm)
	if sm.Chat != chatA1 || sm.MessageID != "SENT2" {
		t.Fatalf("send_media out %+v", sm)
	}
	var ok struct {
		OK        bool   `json:"ok"`
		Chat      string `json:"chat"`
		MessageID string `json:"message_id"`
	}
	decode(t, e.call(cs, "send_reaction", map[string]any{"message_id": "M1", "emoji": "👍"}), &ok)
	if !ok.OK || ok.Chat != chatA1 || ok.MessageID != "M1" {
		t.Fatalf("send_reaction out %+v", ok)
	}
	ok = struct {
		OK        bool   `json:"ok"`
		Chat      string `json:"chat"`
		MessageID string `json:"message_id"`
	}{}
	decode(t, e.call(cs, "mark_read", map[string]any{"message_id": "M1"}), &ok)
	if !ok.OK || ok.Chat != chatA1 || ok.MessageID != "M1" {
		t.Fatalf("mark_read out %+v", ok)
	}
}

func TestErgo_ReactionChatMustMatch(t *testing.T) {
	e := newEnv(t)
	e.saveMsg("M1", chatA1, "hi", nil)
	cs := e.session(e.tokA, true)
	wantErr(t, e.call(cs, "send_reaction", map[string]any{"chat": groupA1, "message_id": "M1", "emoji": "👍"}), "message_not_in_chat")
	wantErr(t, e.call(cs, "mark_read", map[string]any{"chat": groupA1, "message_id": "M1"}), "message_not_in_chat")
	if n := len(e.snd.sends()); n != 0 {
		t.Fatalf("sender called: %+v", e.snd.sends())
	}
	if a := e.lastAudit("agent-a", "send_reaction"); a.Result != "denied" || !strings.Contains(a.Detail, "message_not_in_chat") {
		t.Fatalf("audit %+v", a)
	}
	// A chat outside the agent's projects is refused as before (no hint the message exists).
	wantErr(t, e.call(cs, "send_reaction", map[string]any{"chat": chatB1, "message_id": "M1", "emoji": "👍"}), "not permitted")
	// Matching chat in any accepted format works.
	r := e.call(cs, "send_reaction", map[string]any{"chat": "+905321111111", "message_id": "M1", "emoji": "👍"})
	if r.IsError {
		t.Fatalf("react: %s", text(r))
	}
	if s := e.snd.sends(); len(s) != 1 || s[0].Target != "M1" {
		t.Fatalf("sends %+v", s)
	}
}

func (e *env) open(cs *mcp.ClientSession, args map[string]any) openOut {
	e.t.Helper()
	var o openOut
	decode(e.t, e.call(cs, "open_monitor", args), &o)
	return o
}

func TestErgo_SinceReplaysOnlyInScope(t *testing.T) {
	e := newEnv(t)
	base := time.Now().Add(-time.Hour).Truncate(time.Millisecond)
	at := func(m int) time.Time { return base.Add(time.Duration(m) * time.Minute) }
	e.saveAt("A0", chatA1, at(0), false)
	e.saveAt("A1", chatA1, at(1), false)
	e.saveAt("B1", chatB1, at(2), false) // allowed chat, but another project
	e.saveAt("X1", chatX, at(3), false)  // chat in no project
	e.saveAt("G1", groupA1, at(4), false)
	e.saveAt("A2", chatA1, at(5), true)
	cs := e.session(e.tokA, true)

	o := e.open(cs, map[string]any{"project_id": e.p1.ID, "since": "A0"})
	if o.Replayed != 3 || o.Truncated {
		t.Fatalf("open out %+v", o)
	}
	var w waitOut
	decode(t, e.call(cs, "wait_for_messages", map[string]any{"monitor_id": o.MonitorID, "timeout_s": 1}), &w)
	if got := strings.Join(w.ids(), ","); got != "A1,G1,A2" {
		t.Fatalf("replayed %s", got)
	}
	if w.Cursor != "A2" {
		t.Fatalf("cursor %q", w.Cursor)
	}
	// An empty wait keeps returning the last cursor.
	decode(t, e.call(cs, "wait_for_messages", map[string]any{"monitor_id": o.MonitorID, "timeout_s": 1}), &w)
	if len(w.Events) != 0 || w.Cursor != "A2" {
		t.Fatalf("empty wait %+v", w)
	}

	// Timestamp form (RFC 3339): strictly after.
	o = e.open(cs, map[string]any{"project_id": e.p1.ID, "since": at(1).Format(time.RFC3339Nano)})
	decode(t, e.call(cs, "wait_for_messages", map[string]any{"monitor_id": o.MonitorID, "timeout_s": 1}), &w)
	if got := strings.Join(w.ids(), ","); got != "G1,A2" {
		t.Fatalf("since ts replayed %s", got)
	}

	// include_own=false drops from_me events from replay and live delivery.
	o = e.open(cs, map[string]any{"project_id": e.p1.ID, "since": "A0", "include_own": false})
	if o.Replayed != 2 {
		t.Fatalf("include_own=false open %+v", o)
	}
	e.hub.Publish(model.Event{ID: "L1", Chat: chatA1, FromMe: true, Type: "text", TS: time.Now()}, []string{e.p1.ID})
	e.hub.Publish(model.Event{ID: "L2", Chat: chatA1, FromMe: false, Type: "text", TS: time.Now()}, []string{e.p1.ID})
	decode(t, e.call(cs, "wait_for_messages", map[string]any{"monitor_id": o.MonitorID, "timeout_s": 1}), &w)
	if got := strings.Join(w.ids(), ","); got != "A1,G1,L2" {
		t.Fatalf("include_own=false got %s", got)
	}

	// Unknown id, and an id of a chat outside the project, are both unknown_since.
	for _, id := range []string{"NOPE", "B1", "X1"} {
		wantErr(t, e.call(cs, "open_monitor", map[string]any{"project_id": e.p1.ID, "since": id}), "unknown_since")
	}
	// Default include_own is true.
	o = e.open(cs, map[string]any{"project_id": e.p1.ID})
	e.hub.Publish(model.Event{ID: "L3", Chat: chatA1, FromMe: true, Type: "text", TS: time.Now()}, []string{e.p1.ID})
	decode(t, e.call(cs, "wait_for_messages", map[string]any{"monitor_id": o.MonitorID, "timeout_s": 1}), &w)
	if got := strings.Join(w.ids(), ","); got != "L3" {
		t.Fatalf("default include_own got %s", got)
	}
}

func TestErgo_SinceCapAndRetention(t *testing.T) {
	e := newEnv(t)
	base := time.Now().Add(-2 * time.Hour).Truncate(time.Millisecond)
	e.saveAt("S0", chatA1, base, false)
	for i := 1; i <= monitor.ReplayCap+10; i++ {
		e.saveAt(fmt.Sprintf("S%d", i), chatA1, base.Add(time.Duration(i)*time.Second), false)
	}
	cs := e.session(e.tokA, true)
	o := e.open(cs, map[string]any{"project_id": e.p1.ID, "since": "S0"})
	// The newest monitor.ReplayCap are replayed; the agent fills the gap before them with get_history.
	first := fmt.Sprintf("S%d", 11)
	if o.Replayed != monitor.ReplayCap || !o.Truncated || o.OldestReplayedID != first {
		t.Fatalf("open out %+v", o)
	}
	var w waitOut
	decode(t, e.call(cs, "wait_for_messages", map[string]any{"monitor_id": o.MonitorID, "timeout_s": 1}), &w)
	if len(w.Events) != monitor.ReplayCap || w.Events[0].ID != first || w.Cursor != fmt.Sprintf("S%d", monitor.ReplayCap+10) {
		t.Fatalf("got %d events, first %s, cursor %s", len(w.Events), w.Events[0].ID, w.Cursor)
	}

	// A timestamp older than retention replays what exists and says it is incomplete.
	old := time.Now().Add(-40 * 24 * time.Hour).Format(time.RFC3339)
	e2 := newEnv(t)
	e2.saveAt("R1", chatA1, time.Now().Add(-time.Minute), false)
	cs2 := e2.session(e2.tokA, true)
	o = e2.open(cs2, map[string]any{"project_id": e2.p1.ID, "since": old})
	if o.Replayed != 1 || !o.Truncated {
		t.Fatalf("retention open %+v", o)
	}
	wantErr(t, e2.call(cs2, "open_monitor", map[string]any{"project_id": e2.p1.ID, "since": "yesterday"}), "unknown_since")
}

func TestErgo_ExpiredMonitorSaysHowToResume(t *testing.T) {
	e := newEnv(t)
	cs := e.session(e.tokA, true)
	r := e.call(cs, "wait_for_messages", map[string]any{"monitor_id": "mon_gone", "timeout_s": 1})
	wantErr(t, r, "monitor not found")
	wantErr(t, r, "since")
}

func TestErgo_SinceIDReplaysLateArrivals(t *testing.T) {
	e := newEnv(t)
	now := time.Now().Truncate(time.Millisecond)
	e.saveAt("CUR", chatA1, now, false)
	e.saveAt("LATE", chatA1, now.Add(-10*time.Minute), false) // older ts, stored after the cursor
	cs := e.session(e.tokA, true)
	o := e.open(cs, map[string]any{"project_id": e.p1.ID, "since": "CUR"})
	var w waitOut
	decode(t, e.call(cs, "wait_for_messages", map[string]any{"monitor_id": o.MonitorID, "timeout_s": 1}), &w)
	if got := strings.Join(w.ids(), ","); got != "LATE" || o.Replayed != 1 {
		t.Fatalf("replayed %s (%+v)", got, o)
	}
}

func TestErgo_OldestReplayedIDSkipsFilteredOwn(t *testing.T) {
	e := newEnv(t)
	base := time.Now().Add(-time.Hour).Truncate(time.Millisecond)
	e.saveAt("S0", chatA1, base, false)
	e.saveAt("OWN", chatA1, base.Add(time.Second), true)
	e.saveAt("THEIRS", chatA1, base.Add(2*time.Second), false)
	cs := e.session(e.tokA, true)
	o := e.open(cs, map[string]any{"project_id": e.p1.ID, "since": "S0", "include_own": false})
	if o.Replayed != 1 || o.OldestReplayedID != "THEIRS" {
		t.Fatalf("open out %+v", o)
	}
}

// Message ids are only unique per chat: an id held by two of the agent's chats needs chat,
// and with chat the message of that chat is used.
func TestErgo_AmbiguousMessageIDNeedsChat(t *testing.T) {
	e := newEnv(t)
	e.saveMsg("DUP", chatA1, "one", nil)
	e.saveMsg("DUP", groupA1, "two", nil)
	e.saveMsg("DUP", chatB1, "foreign", nil) // not the agent's: never counts
	cs := e.session(e.tokA, true)
	wantErr(t, e.call(cs, "mark_read", map[string]any{"message_id": "DUP"}), "message_id_ambiguous")
	if n := len(e.snd.sends()); n != 0 {
		t.Fatalf("sender called: %+v", e.snd.sends())
	}
	var ok struct {
		OK   bool   `json:"ok"`
		Chat string `json:"chat"`
	}
	decode(t, e.call(cs, "mark_read", map[string]any{"message_id": "DUP", "chat": groupA1}), &ok)
	if !ok.OK || ok.Chat != groupA1 {
		t.Fatalf("mark_read out %+v", ok)
	}
	// An id only in a foreign chat stays "not found".
	e.saveMsg("ONLYB", chatB1, "x", nil)
	wantErr(t, e.call(cs, "mark_read", map[string]any{"message_id": "ONLYB"}), "message not found")
}
