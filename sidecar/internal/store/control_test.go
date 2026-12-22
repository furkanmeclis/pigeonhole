package store

import (
	"errors"
	"testing"
)

func TestUnarchiveProject(t *testing.T) {
	db, _ := openTemp(t)
	p := mkProject(t, db, "A")
	if err := db.ArchiveProject(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	if err := db.UnarchiveProject(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	act, err := db.ListProjects(ctx, false)
	if err != nil || len(act) != 1 || act[0].Archived {
		t.Fatalf("active=%+v err=%v", act, err)
	}
	if err := db.UnarchiveProject(ctx, "nope"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
}

func TestSetProjectNotes(t *testing.T) {
	db, _ := openTemp(t)
	p := mkProject(t, db, "A")
	if err := db.SetProjectNotes(ctx, p.ID, "hello"); err != nil {
		t.Fatal(err)
	}
	all, _ := db.ListProjects(ctx, true)
	if all[0].Notes != "hello" {
		t.Fatalf("notes=%q", all[0].Notes)
	}
	if err := db.SetProjectNotes(ctx, "nope", "x"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
}

func TestListAgents(t *testing.T) {
	db, _ := openTemp(t)
	p := mkProject(t, db, "A")
	a1, _, err := db.CreateAgent(ctx, "one", true, []string{p.ID})
	if err != nil {
		t.Fatal(err)
	}
	a2, _, err := db.CreateAgent(ctx, "two", false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.RevokeAgent(ctx, a2.ID); err != nil {
		t.Fatal(err)
	}
	as, err := db.ListAgents(ctx)
	if err != nil || len(as) != 2 {
		t.Fatalf("agents=%+v err=%v", as, err)
	}
	byID := map[string]Agent{}
	for _, a := range as {
		byID[a.ID] = a
	}
	g1, g2 := byID[a1.ID], byID[a2.ID]
	if g1.Name != "one" || !g1.CanWrite || g1.RevokedAt != nil || len(g1.ProjectIDs) != 1 || g1.ProjectIDs[0] != p.ID {
		t.Fatalf("a1=%+v", g1)
	}
	if g2.RevokedAt == nil || g2.CanWrite || len(g2.ProjectIDs) != 0 {
		t.Fatalf("a2=%+v", g2)
	}
}

func TestOnAudit_CalledAfterInsert(t *testing.T) {
	db, _ := openTemp(t)
	var got []Entry
	db.OnAudit(func(e Entry) { got = append(got, e) })
	if err := db.Audit(ctx, Entry{Actor: "kullanıcı", Action: "x", Result: "ok"}); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ID == 0 || got[0].Actor != "kullanıcı" || got[0].TS.IsZero() {
		t.Fatalf("got=%+v", got)
	}
	// A failed insert (closed DB) must not call the hook.
	db.Close()
	_ = db.Audit(ctx, Entry{Actor: "a", Action: "y"})
	if len(got) != 1 {
		t.Fatalf("hook called on failed insert: %+v", got)
	}
}
