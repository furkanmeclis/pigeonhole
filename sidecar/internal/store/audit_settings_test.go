package store

import (
	"os"
	"testing"
	"time"
)

func readFile(t *testing.T, p string) []byte {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestAudit_ListFilterOrderLimit(t *testing.T) {
	db, _ := openTemp(t)
	base := time.Now().Add(-time.Hour)
	for i, e := range []Entry{
		{TS: base, Actor: "ui", Action: "project.create"},
		{TS: base.Add(time.Minute), Actor: "agent:1", Action: "send", Target: "1@s.whatsapp.net"},
		{TS: base.Add(2 * time.Minute), Actor: "agent:1", Action: "read"},
	} {
		if err := db.Audit(ctx, e); err != nil {
			t.Fatal(i, err)
		}
	}
	all, err := db.ListAudit(ctx, AuditFilter{})
	if err != nil || len(all) != 3 || all[0].Action != "read" || all[2].Action != "project.create" {
		t.Fatalf("all=%+v err=%v", all, err)
	}
	a, _ := db.ListAudit(ctx, AuditFilter{Actor: "agent:1", Limit: 1})
	if len(a) != 1 || a[0].Action != "read" {
		t.Fatalf("a=%+v", a)
	}
	a, _ = db.ListAudit(ctx, AuditFilter{Action: "send"})
	if len(a) != 1 || a[0].Actor != "agent:1" {
		t.Fatalf("a=%+v", a)
	}
	a, _ = db.ListAudit(ctx, AuditFilter{Target: "1@s.whatsapp.net"})
	if len(a) != 1 || a[0].Action != "send" {
		t.Fatalf("target: %+v", a)
	}
	a, _ = db.ListAudit(ctx, AuditFilter{Before: base.Add(time.Minute)})
	if len(a) != 1 || a[0].Action != "project.create" {
		t.Fatalf("before: %+v", a)
	}
	// zero TS defaults to now
	db.Audit(ctx, Entry{Actor: "x", Action: "y"})
	a, _ = db.ListAudit(ctx, AuditFilter{Actor: "x"})
	if len(a) != 1 || time.Since(a[0].TS) > time.Minute {
		t.Fatalf("default ts: %+v", a)
	}
}

func TestSettings(t *testing.T) {
	db, _ := openTemp(t)
	if _, ok, err := db.GetSetting(ctx, "k"); err != nil || ok {
		t.Fatalf("ok=%v err=%v", ok, err)
	}
	if err := db.SetSetting(ctx, "k", "v1"); err != nil {
		t.Fatal(err)
	}
	if err := db.SetSetting(ctx, "k", "v2"); err != nil {
		t.Fatal(err)
	}
	if v, ok, err := db.GetSetting(ctx, "k"); err != nil || !ok || v != "v2" {
		t.Fatalf("v=%q ok=%v err=%v", v, ok, err)
	}
}

func TestLIDMap(t *testing.T) {
	db, _ := openTemp(t)
	if _, ok, err := db.PNForLID(ctx, "1@lid"); err != nil || ok {
		t.Fatalf("ok=%v err=%v", ok, err)
	}
	if err := db.PutLIDMapping(ctx, "1@lid", "90555@s.whatsapp.net"); err != nil {
		t.Fatal(err)
	}
	if err := db.PutLIDMapping(ctx, "1@lid", "90556@s.whatsapp.net"); err != nil {
		t.Fatal(err)
	}
	if pn, ok, err := db.PNForLID(ctx, "1@lid"); err != nil || !ok || pn != "90556@s.whatsapp.net" {
		t.Fatalf("pn=%q ok=%v err=%v", pn, ok, err)
	}
}
