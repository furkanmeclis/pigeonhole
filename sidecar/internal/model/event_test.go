package model_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/furkanmeclis/pigeonhole/sidecar/internal/model"
)

func TestEvent_JSONUnchangedWithoutExtension(t *testing.T) {
	ev := model.Event{ID: "A", Chat: "905@s.whatsapp.net", Sender: "905@s.whatsapp.net", TS: time.Unix(0, 0).UTC(), Type: "audio",
		Media: &model.Media{Kind: "voice", Mime: "audio/ogg", Size: 10}}
	b, err := json.Marshal(ev)
	if err != nil {
		t.Fatal(err)
	}
	// golden 0.0.1 shape: no "processing", no "transcript" keys
	const golden = `{"id":"A","chat":"905@s.whatsapp.net","sender":"905@s.whatsapp.net","from_me":false,"timestamp":"1970-01-01T00:00:00Z","type":"audio","media":{"kind":"voice","mime":"audio/ogg","size":10}}`
	if string(b) != golden {
		t.Fatalf("got  %s\nwant %s", b, golden)
	}
	if strings.Contains(string(b), "processing") || strings.Contains(string(b), "transcript") {
		t.Fatal(string(b))
	}
}

func TestEvent_TranscriptJSON(t *testing.T) {
	ev := model.Event{ID: "A", Type: "transcript", Processing: &model.Processing{Status: "pending", Kind: "transcript", Note: "n"},
		Transcript: &model.Transcript{Status: "done", Text: "hi", Languages: []string{"tr"}}}
	b, _ := json.Marshal(ev)
	for _, want := range []string{`"processing":{"status":"pending","kind":"transcript","note":"n"}`, `"transcript":{"status":"done","text":"hi","languages":["tr"]}`} {
		if !strings.Contains(string(b), want) {
			t.Fatalf("%s missing %s", b, want)
		}
	}
}
