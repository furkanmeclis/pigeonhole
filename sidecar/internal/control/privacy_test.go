package control

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/furkanmeclis/pigeonhole/sidecar/internal/privacy"
)

func TestMasking_GetDefaultsOff(t *testing.T) {
	e := newAPIEnv(t)
	var st maskingState
	e.ok("GET", "/api/privacy/masking", nil, &st)
	if st.Config.Enabled || strings.Join(st.Config.Categories, ",") != "iban,tckn,card" ||
		strings.Join(st.Categories, ",") != "iban,tckn,card,phone,email" {
		t.Fatalf("%+v", st)
	}
}

func TestMasking_PutValidatesSavesAuditsAndStreams(t *testing.T) {
	e := newAPIEnv(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	lines := (&extEnv{apiEnv: e}).events(ctx)
	code, b := e.req("PUT", "/api/privacy/masking", map[string]any{"categories": []string{"ssn"}}, nil)
	if code != 400 || !strings.Contains(string(b), `categories: unknown category \"ssn\"`) {
		t.Fatalf("%d %s", code, b)
	}
	if code, _ := e.req("PUT", "/api/privacy/masking", map[string]any{"bogus": true}, nil); code != 400 {
		t.Fatalf("unknown field %d", code)
	}
	var st maskingState
	e.ok("PUT", "/api/privacy/masking", map[string]any{"enabled": true, "categories": []string{"iban", "email"}}, &st)
	if !st.Config.Enabled || strings.Join(st.Config.Categories, ",") != "iban,email" {
		t.Fatalf("%+v", st)
	}
	// partial update keeps the rest
	e.ok("PUT", "/api/privacy/masking", map[string]any{"projects": []string{"p1"}}, &st)
	if !st.Config.Enabled || len(st.Config.Categories) != 2 || st.Config.Projects[0] != "p1" {
		t.Fatalf("%+v", st)
	}
	if c := privacy.Load(context.Background(), e.db); !c.Enabled || c.Projects[0] != "p1" {
		t.Fatalf("stored %+v", c)
	}
	a := e.lastAudit("settings.privacy")
	if a.Target != "masking" || a.Result != "ok" || !strings.Contains(a.Detail, "projects=p1") {
		t.Fatalf("audit %+v", a)
	}
	waitFor(t, lines, "event: privacy")
	d := waitFor(t, lines, "data: ")
	var ev maskingState
	if json.Unmarshal([]byte(strings.TrimPrefix(d, "data: ")), &ev) != nil || !ev.Config.Enabled {
		t.Fatalf("sse %q", d)
	}
	var list []struct {
		ID      string
		Enabled bool
	}
	e.ok("GET", "/api/extensions", nil, &list)
	if len(list) != 1 || list[0].ID != "transcribe" {
		t.Fatalf("%+v", list)
	}
}
