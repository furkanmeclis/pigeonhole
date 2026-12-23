package control

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/furkanmeclis/pigeonhole/sidecar/internal/alerts"
)

type fakeKwSink struct{ got []alerts.Config }

func (f *fakeKwSink) Set(c alerts.Config) { f.got = append(f.got, c) }

func TestKeywords_GetPutAuditStream(t *testing.T) {
	e := newAPIEnv(t)
	sink := &fakeKwSink{}
	e.api.d.Keywords = sink
	var st keywordsState
	e.ok("GET", "/api/alerts/keywords", nil, &st)
	if st.Config.Enabled || !st.Config.Notify || len(st.Config.Words) != 0 || st.Max != 100 {
		t.Fatalf("%+v", st)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	lines := (&extEnv{apiEnv: e}).events(ctx)

	code, b := e.req("PUT", "/api/alerts/keywords", map[string]any{"words": []map[string]any{{"text": " "}}}, nil)
	if code != 400 || !strings.Contains(string(b), "words: text is empty") {
		t.Fatalf("%d %s", code, b)
	}
	if code, _ := e.req("PUT", "/api/alerts/keywords", map[string]any{"bogus": 1}, nil); code != 400 {
		t.Fatal(code)
	}
	e.ok("PUT", "/api/alerts/keywords", map[string]any{"enabled": true,
		"words": []map[string]any{{"text": "Acil"}, {"text": "fatura", "mode": "contains", "projects": []string{"p1"}}}}, &st)
	if !st.Config.Enabled || len(st.Config.Words) != 2 || !strings.HasPrefix(st.Config.Words[0].ID, "kw_") ||
		st.Config.Words[0].Mode != "word" || st.Config.Words[1].Projects[0] != "p1" {
		t.Fatalf("%+v", st)
	}
	id0 := st.Config.Words[0].ID
	if len(sink.got) != 1 || !sink.got[0].Enabled {
		t.Fatalf("sink %+v", sink.got)
	}
	// partial: notify only; words keep their ids
	e.ok("PUT", "/api/alerts/keywords", map[string]any{"notify": false}, &st)
	if st.Config.Notify || len(st.Config.Words) != 2 || st.Config.Words[0].ID != id0 || !st.Config.Enabled {
		t.Fatalf("%+v", st)
	}
	// replacing the list: a word sent without id gets a fresh one even at the same position
	e.ok("PUT", "/api/alerts/keywords", map[string]any{"words": []map[string]any{{"text": "yeni"}}}, &st)
	if len(st.Config.Words) != 1 || st.Config.Words[0].ID == id0 || st.Config.Words[0].Mode != "word" {
		t.Fatalf("%+v", st)
	}
	a := e.lastAudit("settings.alerts")
	if a.Target != "keywords" || strings.Contains(a.Detail, "yeni") || !strings.Contains(a.Detail, "words=kw_") {
		t.Fatalf("audit %+v", a)
	}
	waitFor(t, lines, "event: alerts")
	d := waitFor(t, lines, "data: ")
	var ev keywordsState
	if json.Unmarshal([]byte(strings.TrimPrefix(d, "data: ")), &ev) != nil || !ev.Config.Enabled {
		t.Fatalf("sse %q", d)
	}
	e.api.NotifyKeyword("Ali", "acil")
	waitFor(t, lines, "event: keyword_alert")
	if d := waitFor(t, lines, "data: "); d != `data: {"chat":"Ali","keyword":"acil"}` {
		t.Fatalf("%q", d)
	}
}
