package control

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/furkanmeclis/pigeonhole/sidecar/internal/ext/redact"
)

func TestRedact_GetDefaultsOff(t *testing.T) {
	e := newAPIEnv(t)
	var st redactState
	e.ok("GET", "/api/extensions/redact", nil, &st)
	if st.ID != "redact" || st.Config.Enabled || strings.Join(st.Config.Categories, ",") != "iban,tckn,card" ||
		strings.Join(st.Categories, ",") != "iban,tckn,card,phone,email" {
		t.Fatalf("%+v", st)
	}
}

func TestRedact_PutValidatesSavesAuditsAndStreams(t *testing.T) {
	e := newAPIEnv(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	lines := (&extEnv{apiEnv: e}).events(ctx)
	code, b := e.req("PUT", "/api/extensions/redact", map[string]any{"categories": []string{"ssn"}}, nil)
	if code != 400 || !strings.Contains(string(b), `categories: unknown category \"ssn\"`) {
		t.Fatalf("%d %s", code, b)
	}
	if code, _ := e.req("PUT", "/api/extensions/redact", map[string]any{"bogus": true}, nil); code != 400 {
		t.Fatalf("unknown field %d", code)
	}
	var st redactState
	e.ok("PUT", "/api/extensions/redact", map[string]any{"enabled": true, "categories": []string{"iban", "email"}}, &st)
	if !st.Config.Enabled || strings.Join(st.Config.Categories, ",") != "iban,email" {
		t.Fatalf("%+v", st)
	}
	// partial update keeps the rest
	e.ok("PUT", "/api/extensions/redact", map[string]any{"projects": []string{"p1"}}, &st)
	if !st.Config.Enabled || len(st.Config.Categories) != 2 || st.Config.Projects[0] != "p1" {
		t.Fatalf("%+v", st)
	}
	if c := redact.Load(context.Background(), e.db); !c.Enabled || c.Projects[0] != "p1" {
		t.Fatalf("stored %+v", c)
	}
	a := e.lastAudit("extension.config")
	if a.Target != "redact" || a.Result != "ok" || !strings.Contains(a.Detail, "projects=p1") {
		t.Fatalf("audit %+v", a)
	}
	waitFor(t, lines, "event: extensions")
	d := waitFor(t, lines, "data: ")
	var ev redactState
	if json.Unmarshal([]byte(strings.TrimPrefix(d, "data: ")), &ev) != nil || ev.ID != "redact" {
		t.Fatalf("sse %q", d)
	}
	var list []struct {
		ID      string
		Enabled bool
	}
	e.ok("GET", "/api/extensions", nil, &list)
	if len(list) != 2 || list[1].ID != "redact" || !list[1].Enabled {
		t.Fatalf("%+v", list)
	}
}
