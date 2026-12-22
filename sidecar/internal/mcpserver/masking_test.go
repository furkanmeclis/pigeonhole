package mcpserver

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/furkanmeclis/pigeonhole/sidecar/internal/model"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/privacy"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/store"
)

const (
	testIBAN  = "TR330006100519786457841326"
	testCard  = "4111 1111 1111 1111"
	plainText = "IBAN " + testIBAN + " card " + testCard
	maskedTxt = "IBAN [IBAN] card [CARD]"
)

func (e *env) setRedact(on bool, projects ...string) {
	e.t.Helper()
	c := privacy.Default()
	c.Enabled, c.Projects = on, projects
	if err := privacy.Save(context.Background(), e.db, c); err != nil {
		e.t.Fatal(err)
	}
}

// waitOne opens a monitor on project pid, publishes ev to it and returns the raw result JSON.
func (e *env) waitOne(tok, pid string, ev model.Event) (string, []model.Event) {
	e.t.Helper()
	cs := e.session(tok, true)
	var om struct {
		MonitorID string `json:"monitor_id"`
	}
	decode(e.t, e.call(cs, "open_monitor", map[string]any{"project_id": pid}), &om)
	e.hub.Publish(ev, []string{pid})
	r := e.call(cs, "wait_for_messages", map[string]any{"monitor_id": om.MonitorID, "timeout_s": 5})
	var out struct{ Events []model.Event }
	decode(e.t, r, &out)
	b, _ := json.Marshal(r.StructuredContent)
	return string(b), out.Events
}

func richEvent() model.Event {
	return model.Event{ID: "E1", Chat: chatA1, Sender: chatA1, SenderName: "Ali", Type: "image", Text: plainText, TS: time.Now(),
		Media:      &model.Media{Kind: "image", Caption: "kart " + testCard},
		Quoted:     &model.Quoted{ID: "Q1", Text: testIBAN, Sender: chatA1},
		Transcript: &model.Transcript{Status: "done", Text: testIBAN, Segments: []model.Segment{{Text: testCard}}}}
}

func TestMCP_RedactOffIsIdentical(t *testing.T) {
	e := newEnv(t)
	raw, evs := e.waitOne(e.tokA, e.p1.ID, richEvent())
	if len(evs) != 1 || evs[0].Text != plainText || strings.Contains(raw, "[IBAN]") {
		t.Fatalf("%s", raw)
	}
	if strings.Contains(e.lastAudit("agent-a", "wait_for_messages").Detail, "redacted") {
		t.Fatal("audit mentions redaction while off")
	}
}

func TestMCP_RedactWaitForMessages(t *testing.T) {
	e := newEnv(t)
	e.setRedact(true)
	ev := richEvent()
	raw, evs := e.waitOne(e.tokA, e.p1.ID, ev)
	if len(evs) != 1 {
		t.Fatalf("%s", raw)
	}
	got := evs[0]
	if got.Text != maskedTxt || got.Media.Caption != "kart [CARD]" || got.Quoted.Text != "[IBAN]" ||
		got.Transcript.Text != "[IBAN]" || got.Transcript.Segments[0].Text != "[CARD]" {
		t.Fatalf("%s", raw)
	}
	if got.ID != "E1" || got.Chat != chatA1 || got.Sender != chatA1 || got.SenderName != "Ali" || got.Quoted.ID != "Q1" {
		t.Fatalf("identifiers changed: %s", raw)
	}
	if strings.Contains(raw, "4111") || strings.Contains(raw, "TR33") {
		t.Fatalf("leak: %s", raw)
	}
	a := e.lastAudit("agent-a", "wait_for_messages")
	if !strings.Contains(a.Detail, "redacted=6") || strings.Contains(a.Detail, "TR33") {
		t.Fatalf("audit %+v", a)
	}
	// the published event itself is untouched (other monitors, other projects)
	if ev.Text != plainText || ev.Media.Caption != "kart "+testCard || ev.Quoted.Text != testIBAN || ev.Transcript.Text != testIBAN {
		t.Fatal("hub event mutated")
	}
}

func TestMCP_RedactOtherProjectNotMasked(t *testing.T) {
	e := newEnv(t)
	e.setRedact(true, e.p2.ID) // only Beta
	_, evs := e.waitOne(e.tokA, e.p1.ID, richEvent())
	if len(evs) != 1 || evs[0].Text != plainText {
		t.Fatalf("%+v", evs)
	}
}

func TestMCP_RedactAnyOfAgentsProjects(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	p4, err := e.db.CreateProject(ctx, "Delta", "#000")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.db.AddMember(ctx, p4.ID, store.Member{Kind: "contact", JID: chatA1, DisplayName: "Ali"}); err != nil {
		t.Fatal(err)
	}
	e.gate.Reload(ctx)
	_, tok, err := e.db.CreateAgent(ctx, "agent-d", false, []string{e.p1.ID, p4.ID})
	if err != nil {
		t.Fatal(err)
	}
	e.setRedact(true, p4.ID) // masking on for Delta only; the agent reads through Alpha
	_, evs := e.waitOne(tok, e.p1.ID, richEvent())
	if len(evs) != 1 || evs[0].Text != maskedTxt {
		t.Fatalf("%+v", evs)
	}
	// agent A is not in Delta: the same chat read through Alpha is not masked for it
	_, evs = e.waitOne(e.tokA, e.p1.ID, richEvent())
	if len(evs) != 1 || evs[0].Text != plainText {
		t.Fatalf("%+v", evs)
	}
}

func TestMCP_RedactHistoryAndTranscript(t *testing.T) {
	e := newEnv(t)
	e.saveMsg("T1", chatA1, plainText, nil)
	e.voiceMsg("V1", chatA1)
	e.storeTranscript(chatA1, "V1", model.Transcript{Status: "done", Text: "kart " + testCard, Segments: []model.Segment{{Text: testIBAN}}}, "")
	cs := e.session(e.tokA, true)
	e.setRedact(true)
	r := e.call(cs, "get_history", map[string]any{"project_id": e.p1.ID, "chat": chatA1})
	var h struct{ Events []model.Event }
	decode(t, r, &h)
	for _, ev := range h.Events {
		switch ev.ID {
		case "T1":
			if ev.Text != maskedTxt {
				t.Fatalf("%+v", ev)
			}
		case "V1":
			if ev.Transcript == nil || ev.Transcript.Text != "kart [CARD]" || ev.Transcript.Segments[0].Text != "[IBAN]" {
				t.Fatalf("%+v", ev.Transcript)
			}
		}
	}
	if a := e.lastAudit("agent-a", "get_history"); !strings.Contains(a.Detail, "redacted=4") {
		t.Fatalf("audit %+v", a)
	}
	var tr transcriptOut
	decode(t, e.call(cs, "get_transcript", map[string]any{"message_id": "V1"}), &tr)
	if tr.Transcript == nil || tr.Transcript.Text != "kart [CARD]" || tr.Transcript.Segments[0].Text != "[IBAN]" {
		t.Fatalf("%+v", tr)
	}
	if a := e.lastAudit("agent-a", "get_transcript"); !strings.Contains(a.Detail, "redacted=2") {
		t.Fatalf("audit %+v", a)
	}
	// storage keeps the original
	ev, err := e.db.MessageInChat(context.Background(), chatA1, "T1")
	if err != nil || ev.Text != plainText {
		t.Fatalf("stored %q %v", ev.Text, err)
	}
	// nothing to mask: no audit count
	e.saveMsg("T2", chatB1, "hello", nil)
	csB := e.session(e.tokB, true)
	e.call(csB, "get_history", map[string]any{"project_id": e.p2.ID, "chat": chatB1})
	if a := e.lastAudit("agent-b", "get_history"); strings.Contains(a.Detail, "redacted") {
		t.Fatalf("audit %+v", a)
	}
}

func TestMCP_HelloListsMasking(t *testing.T) {
	e := newEnv(t)
	type helloRes struct {
		Extensions []string `json:"extensions"`
		Features   []string `json:"features"`
		Notes      []string `json:"notes"`
	}
	var h helloRes
	cs := e.session(e.tokA, false)
	r := e.call(cs, "hello", map[string]any{"client": "c", "purpose": "p"})
	decode(t, r, &h)
	if b, _ := json.Marshal(r.StructuredContent); strings.Contains(string(b), "extensions") || strings.Contains(string(b), "features") || strings.Contains(string(b), "notes") {
		t.Fatalf("%s", b)
	}
	e.setRedact(true, e.p1.ID)
	h = helloRes{}
	decode(t, e.call(e.session(e.tokA, false), "hello", map[string]any{"client": "c", "purpose": "p"}), &h)
	if len(h.Extensions) != 0 || len(h.Features) != 1 || h.Features[0] != "masking" || len(h.Notes) != 1 || !strings.Contains(h.Notes[0], "[IBAN]") {
		t.Fatalf("%+v", h)
	}
	h = helloRes{}
	decode(t, e.call(e.session(e.tokB, false), "hello", map[string]any{"client": "c", "purpose": "p"}), &h)
	if len(h.Features) != 0 || len(h.Notes) != 0 {
		t.Fatalf("other project: %+v", h)
	}
}
