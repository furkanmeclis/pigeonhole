package main

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/furkanmeclis/pigeonhole/sidecar/internal/app"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/store"
)

func TestSeed(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := Seed(ctx, db, time.Now()); err != nil {
		t.Fatal(err)
	}

	ps, err := db.ListProjects(ctx, true)
	if err != nil || len(ps) != 3 {
		t.Fatalf("projects = %d, %v", len(ps), err)
	}
	groups := 0
	for _, p := range ps {
		ms, err := db.ListMembers(ctx, p.ID)
		if err != nil || len(ms) == 0 {
			t.Fatalf("%s members = %d, %v", p.Name, len(ms), err)
		}
		for _, m := range ms {
			if m.Kind == "group" {
				groups++
			} else if len(m.PN) != 13 || m.PN[:11] != "+9055500000" {
				t.Fatalf("non-demo number %q", m.PN)
			}
		}
	}
	if groups != 1 {
		t.Fatalf("groups = %d", groups)
	}
	as, err := db.ListAgents(ctx)
	if err != nil || len(as) != 2 {
		t.Fatalf("agents = %d, %v", len(as), err)
	}
	es, err := db.ListAudit(ctx, store.AuditFilter{Limit: 1000})
	if err != nil || len(es) < 35 || len(es) > 60 {
		t.Fatalf("audit = %d, %v", len(es), err)
	}
	if ack, ok, _ := db.GetSetting(ctx, "risk_ack"); !ok || ack == "" {
		t.Fatal("risk_ack not set")
	}
	if v, ok, _ := db.GetSetting(ctx, app.LimiterKey); !ok {
		t.Fatal("limiter window not set")
	} else if ts := []time.Time{}; json.Unmarshal([]byte(v), &ts) != nil || len(ts) != 37 {
		t.Fatalf("limiter window = %q", v)
	}
	h, err := db.History(ctx, "905550000010@s.whatsapp.net", time.Now().Add(time.Minute), 10)
	if err != nil || len(h) != 2 {
		t.Fatalf("history = %d, %v", len(h), err)
	}
}
