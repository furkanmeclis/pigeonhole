package mcpserver

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/furkanmeclis/pigeonhole/sidecar/internal/ext/transcribe"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/model"
)

type fakeTx struct {
	mu       sync.Mutex
	enabled  bool
	err      error
	enqueued []string
}

func (f *fakeTx) Enqueue(_ context.Context, chat, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return f.err
	}
	f.enqueued = append(f.enqueued, chat+"/"+id)
	return nil
}

func (f *fakeTx) Enabled(projectIDs []string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.enabled && len(projectIDs) > 0
}

func (f *fakeTx) set(on bool) { f.mu.Lock(); f.enabled = on; f.mu.Unlock() }

func (e *env) voiceMsg(id, chat string) {
	e.t.Helper()
	ev := model.Event{ID: id, Chat: chat, Sender: chat, TS: time.Now(), Type: "audio", Media: &model.Media{Kind: "voice", Mime: "audio/ogg", Size: 5}}
	if err := e.db.SaveMessage(context.Background(), ev); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) storeTranscript(chat, id string, tr model.Transcript, kf string) {
	e.t.Helper()
	ctx := context.Background()
	if _, err := e.db.PutTranscriptPending(ctx, chat, id, "audio", time.Now()); err != nil {
		e.t.Fatal(err)
	}
	if err := e.db.FinishTranscript(ctx, chat, id, tr, kf, time.Now()); err != nil {
		e.t.Fatal(err)
	}
}

func TestMCP_GetTranscriptDone(t *testing.T) {
	e := newEnv(t)
	e.voiceMsg("V1", chatA1)
	e.storeTranscript(chatA1, "V1", model.Transcript{Status: "done", Text: "gizli metin", Languages: []string{"tr"}, Model: "base"}, "")
	e.voiceMsg("V2", chatA1)
	cs := e.session(e.tokA, true)
	var out transcriptOut
	decode(t, e.call(cs, "get_transcript", map[string]any{"message_id": "V1"}), &out)
	if out.Status != "done" || out.Transcript == nil || out.Transcript.Text != "gizli metin" || out.Chat != chatA1 || out.MessageID != "V1" {
		t.Fatalf("%+v", out)
	}
	a := e.lastAudit("agent-a", "get_transcript")
	if a.Result != "ok" || strings.Contains(a.Detail, "gizli") || !strings.Contains(a.Detail, "status=done") {
		t.Fatalf("audit %+v", a)
	}
	out = transcriptOut{}
	decode(t, e.call(cs, "get_transcript", map[string]any{"message_id": "V2", "chat": chatA1}), &out)
	if out.Status != "none" || out.Transcript != nil {
		t.Fatalf("%+v", out)
	}
	e.db.PutTranscriptPending(context.Background(), chatA1, "V2", "audio", time.Now())
	decode(t, e.call(cs, "get_transcript", map[string]any{"message_id": "V2"}), &out)
	if out.Status != "pending" || out.Transcript != nil {
		t.Fatalf("%+v", out)
	}
}

func TestMCP_GetTranscriptOtherProjectNotFound(t *testing.T) {
	e := newEnv(t)
	e.voiceMsg("VB", chatB1)
	e.storeTranscript(chatB1, "VB", model.Transcript{Status: "done", Text: "secret"}, "")
	cs := e.session(e.tokA, true)
	r := e.call(cs, "get_transcript", map[string]any{"message_id": "VB"})
	wantErr(t, r, "message not found")
	if strings.Contains(text(r), "secret") {
		t.Fatal("leak")
	}
}

func TestMCP_TranscribeOffDenied(t *testing.T) {
	e := newEnv(t)
	e.voiceMsg("V1", chatA1)
	cs := e.session(e.tokA, true)
	wantErr(t, e.call(cs, "transcribe", map[string]any{"message_id": "V1"}), "transcription is off for this chat")
	if a := e.lastAudit("agent-a", "transcribe"); a.Result != "denied" {
		t.Fatalf("audit %+v", a)
	}
	if len(e.tx.enqueued) != 0 {
		t.Fatal("enqueued while off")
	}
}

func TestMCP_TranscribeQueuedReadOnlyAgentAllowed(t *testing.T) {
	e := newEnv(t)
	e.tx.set(true)
	e.voiceMsg("V1", chatA1)
	cs := e.session(e.tokRO, true) // no write permission needed: nothing is sent
	var out struct{ Chat, MessageID, Status string }
	r := e.call(cs, "transcribe", map[string]any{"message_id": "V1"})
	decode(t, r, &out)
	if out.Status != "queued" || len(e.tx.enqueued) != 1 || e.tx.enqueued[0] != chatA1+"/V1" {
		t.Fatalf("%+v %v", out, e.tx.enqueued)
	}
	e.tx.err = transcribe.ErrBusy
	wantErr(t, e.call(cs, "transcribe", map[string]any{"message_id": "V1"}), "transcription queue is full, try later")
}

func TestMCP_TranscribeRateLimit(t *testing.T) {
	e := newEnv(t)
	e.tx.set(true)
	e.voiceMsg("V1", chatA1)
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	var mu sync.Mutex
	e.srvInt.txNow = func() time.Time { mu.Lock(); defer mu.Unlock(); return now }
	cs := e.session(e.tokA, true)
	for i := 0; i < 10; i++ {
		if r := e.call(cs, "transcribe", map[string]any{"message_id": "V1"}); r.IsError {
			t.Fatalf("call %d: %s", i, text(r))
		}
	}
	wantErr(t, e.call(cs, "transcribe", map[string]any{"message_id": "V1"}), "rate limited: transcribe allows 10 per hour")
	// another agent has its own window
	e.voiceMsg("VB", chatB1)
	if r := e.call(e.session(e.tokB, true), "transcribe", map[string]any{"message_id": "VB"}); r.IsError {
		t.Fatal(text(r))
	}
	mu.Lock()
	now = now.Add(61 * time.Minute)
	mu.Unlock()
	if r := e.call(cs, "transcribe", map[string]any{"message_id": "V1"}); r.IsError {
		t.Fatalf("after an hour: %s", text(r))
	}
}

func TestMCP_TranscribeNoMedia(t *testing.T) {
	e := newEnv(t)
	e.tx.set(true)
	e.saveMsg("T1", chatA1, "hello", nil)
	e.saveMsg("I1", chatA1, "", &model.Media{Kind: "image", Mime: "image/png"})
	cs := e.session(e.tokA, true)
	wantErr(t, e.call(cs, "transcribe", map[string]any{"message_id": "T1"}), "message has no audio or video")
	wantErr(t, e.call(cs, "transcribe", map[string]any{"message_id": "I1"}), "message has no audio or video")
	wantErr(t, e.call(cs, "transcribe", map[string]any{"message_id": "nope"}), "message not found")
	if len(e.tx.enqueued) != 0 {
		t.Fatal("enqueued")
	}
}

func TestMCP_GetMediaKeyframe(t *testing.T) {
	e := newEnv(t)
	ev := model.Event{ID: "VID", Chat: chatA1, Sender: chatA1, TS: time.Now(), Type: "video", Media: &model.Media{Kind: "video", Mime: "video/mp4", Size: 5}}
	e.db.SaveMessage(context.Background(), ev)
	kf := filepath.Join(e.mediaDir, chatA1, "VID.kf")
	os.MkdirAll(kf, 0o700)
	jpg := []byte("\xff\xd8\xff\xe0fakejpeg")
	os.WriteFile(filepath.Join(kf, "02.jpg"), jpg, 0o600)
	e.storeTranscript(chatA1, "VID", model.Transcript{Status: "done", Keyframes: []model.Keyframe{{Index: 1}, {Index: 2, AtS: 10}}}, kf)
	cs := e.session(e.tokA, true)
	r := e.call(cs, "get_media", map[string]any{"message_id": "VID", "keyframe": 2})
	if r.IsError {
		t.Fatal(text(r))
	}
	img, ok := r.Content[0].(*mcp.ImageContent)
	if !ok || img.MIMEType != "image/jpeg" || string(img.Data) != string(jpg) {
		t.Fatalf("%+v", r.Content)
	}
	wantErr(t, e.call(cs, "get_media", map[string]any{"message_id": "VID", "keyframe": 99}), "media unavailable")
	wantErr(t, e.call(cs, "get_media", map[string]any{"message_id": "VID", "keyframe": 1}), "media unavailable") // file missing
	if e.md.count() != 0 {
		t.Fatal("keyframe request must not download the video")
	}
	// a keyframe dir outside the media dir is never served
	ev.ID = "VID2"
	e.db.SaveMessage(context.Background(), ev)
	outside := t.TempDir()
	os.WriteFile(filepath.Join(outside, "01.jpg"), jpg, 0o600)
	e.storeTranscript(chatA1, "VID2", model.Transcript{Status: "done"}, outside)
	wantErr(t, e.call(cs, "get_media", map[string]any{"message_id": "VID2", "keyframe": 1}), "media unavailable")
}

func TestMCP_HelloExtensionsOmittedWhenOff(t *testing.T) {
	e := newEnv(t)
	cs := e.session(e.tokA, false)
	r := e.call(cs, "hello", map[string]any{"client": "c", "purpose": "p"})
	b, _ := json.Marshal(r.StructuredContent)
	if strings.Contains(string(b), "extensions") {
		t.Fatalf("hello: %s", b)
	}
	e.tx.set(true)
	cs = e.session(e.tokA, false)
	r = e.call(cs, "hello", map[string]any{"client": "c", "purpose": "p"})
	var out struct{ Extensions []string }
	decode(t, r, &out)
	if len(out.Extensions) != 1 || out.Extensions[0] != "transcribe" {
		t.Fatalf("%+v", out)
	}
}

func TestMCP_HistoryCarriesTranscript(t *testing.T) {
	e := newEnv(t)
	e.voiceMsg("V1", chatA1)
	e.storeTranscript(chatA1, "V1", model.Transcript{Status: "done", Text: "merhaba"}, "")
	e.saveMsg("T1", chatA1, "plain", nil)
	cs := e.session(e.tokA, true)
	r := e.call(cs, "get_history", map[string]any{"project_id": e.p1.ID, "chat": chatA1})
	var out struct{ Events []model.Event }
	decode(t, r, &out)
	if len(out.Events) != 2 {
		t.Fatalf("%+v", out)
	}
	for _, ev := range out.Events {
		if ev.ID == "V1" && (ev.Transcript == nil || ev.Transcript.Text != "merhaba") {
			t.Fatalf("%+v", ev)
		}
		if ev.ID == "T1" && ev.Transcript != nil {
			t.Fatalf("%+v", ev)
		}
	}
	b, _ := json.Marshal(r.StructuredContent)
	if strings.Count(string(b), `"transcript"`) != 1 {
		t.Fatalf("%s", b)
	}
}

func TestMCP_TranscriptToolsBlockedWhenReadsBlocked(t *testing.T) {
	e := newEnv(t)
	e.tx.set(true)
	e.voiceMsg("V1", chatA1)
	cs := e.session(e.tokA, true)
	e.lim.SetBlockReads(true)
	e.lim.SetKill(true)
	for _, name := range []string{"get_transcript", "transcribe"} {
		wantErr(t, e.call(cs, name, map[string]any{"message_id": "V1"}), "Agent access is paused by the owner.")
	}
	if len(e.tx.enqueued) != 0 {
		t.Fatal("enqueued while paused")
	}
}
