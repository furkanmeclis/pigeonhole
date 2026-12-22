package store

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"testing"
	"time"

	"github.com/furkanmeclis/pigeonhole/sidecar/internal/model"
)

var ctx = context.Background()

func mkProject(t *testing.T, db *DB, name string) Project {
	t.Helper()
	p, err := db.CreateProject(ctx, name, "#fff")
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestProjects_CreateListArchive(t *testing.T) {
	db, _ := openTemp(t)
	a := mkProject(t, db, "A")
	b := mkProject(t, db, "B")
	if a.ID == "" || len(a.ID) != 32 || a.ID == b.ID || a.Name != "A" || a.Color != "#fff" || a.Archived {
		t.Fatalf("bad project %+v", a)
	}
	if err := db.ArchiveProject(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	act, err := db.ListProjects(ctx, false)
	if err != nil || len(act) != 1 || act[0].ID != b.ID {
		t.Fatalf("active=%+v err=%v", act, err)
	}
	all, err := db.ListProjects(ctx, true)
	if err != nil || len(all) != 2 {
		t.Fatalf("all=%+v err=%v", all, err)
	}
	if err := db.ArchiveProject(ctx, "nope"); err != ErrNotFound {
		t.Fatalf("want ErrNotFound got %v", err)
	}
}

func TestMembershipIndex_ExcludesArchived(t *testing.T) {
	db, _ := openTemp(t)
	a := mkProject(t, db, "A")
	b := mkProject(t, db, "B")
	for _, p := range []Project{a, b} {
		if err := db.AddMember(ctx, p.ID, Member{Kind: "contact", JID: "1@s.whatsapp.net"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.AddMember(ctx, a.ID, Member{Kind: "group", JID: "g@g.us"}); err != nil {
		t.Fatal(err)
	}
	if err := db.ArchiveProject(ctx, b.ID); err != nil {
		t.Fatal(err)
	}
	idx, err := db.MembershipIndex(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string][]string{"1@s.whatsapp.net": {a.ID}, "g@g.us": {a.ID}}
	if !reflect.DeepEqual(idx, want) {
		t.Fatalf("idx=%v want=%v", idx, want)
	}
}

func TestAddMember_BadKindAndProject(t *testing.T) {
	db, _ := openTemp(t)
	a := mkProject(t, db, "A")
	if err := db.AddMember(ctx, a.ID, Member{Kind: "bogus", JID: "x"}); err == nil {
		t.Fatal("bad kind must fail")
	}
	if err := db.AddMember(ctx, "missing", Member{Kind: "contact", JID: "x"}); err == nil {
		t.Fatal("missing project must fail")
	}
	// re-add updates name
	if err := db.AddMember(ctx, a.ID, Member{Kind: "contact", JID: "x", DisplayName: "one"}); err != nil {
		t.Fatal(err)
	}
	if err := db.AddMember(ctx, a.ID, Member{Kind: "contact", JID: "x", DisplayName: "two"}); err != nil {
		t.Fatal(err)
	}
	ms, err := db.ListMembers(ctx, a.ID)
	if err != nil || len(ms) != 1 || ms[0].DisplayName != "two" {
		t.Fatalf("ms=%+v err=%v", ms, err)
	}
}

func mediaMsg(t *testing.T, db *DB, chat, id, path string, ts time.Time) {
	t.Helper()
	if err := db.SaveMessage(ctx, model.Event{ID: id, Chat: chat, Sender: chat, TS: ts, Type: "image",
		Media: &model.Media{Kind: "image", Mime: "image/jpeg", Size: 3, Path: path}}); err != nil {
		t.Fatal(err)
	}
}

func TestRemoveMember_OrphanDeletesMessagesAndMedia(t *testing.T) {
	db, p := openTemp(t)
	a := mkProject(t, db, "A")
	chat := "1@s.whatsapp.net"
	if err := db.AddMember(ctx, a.ID, Member{Kind: "contact", JID: chat}); err != nil {
		t.Fatal(err)
	}
	f := filepath.Join(filepath.Dir(p), "media", "x.jpg")
	os.MkdirAll(filepath.Dir(f), 0o700)
	if err := os.WriteFile(f, []byte("abc"), 0o600); err != nil {
		t.Fatal(err)
	}
	mediaMsg(t, db, chat, "m1", f, time.Now())
	mediaMsg(t, db, "other@s.whatsapp.net", "m2", "", time.Now())
	orphaned, err := db.RemoveMember(ctx, a.ID, chat)
	if err != nil || !orphaned {
		t.Fatalf("orphaned=%v err=%v", orphaned, err)
	}
	if _, err := os.Stat(f); !os.IsNotExist(err) {
		t.Fatalf("media file must be gone: %v", err)
	}
	h, err := db.History(ctx, chat, time.Time{}, 10)
	if err != nil || len(h) != 0 {
		t.Fatalf("history=%v err=%v", h, err)
	}
	h, _ = db.History(ctx, "other@s.whatsapp.net", time.Time{}, 10)
	if len(h) != 1 {
		t.Fatalf("other chat must survive: %v", h)
	}
}

func TestRemoveMember_MissingMediaFileIgnored(t *testing.T) {
	db, p := openTemp(t)
	a := mkProject(t, db, "A")
	chat := "1@s.whatsapp.net"
	db.AddMember(ctx, a.ID, Member{Kind: "contact", JID: chat})
	mediaMsg(t, db, chat, "m1", filepath.Join(filepath.Dir(p), "media", "gone.jpg"), time.Now())
	if orphaned, err := db.RemoveMember(ctx, a.ID, chat); err != nil || !orphaned {
		t.Fatalf("orphaned=%v err=%v", orphaned, err)
	}
}

func TestRemoveMember_StillInOtherProjectKeepsData(t *testing.T) {
	db, p := openTemp(t)
	a := mkProject(t, db, "A")
	b := mkProject(t, db, "B")
	chat := "1@s.whatsapp.net"
	db.AddMember(ctx, a.ID, Member{Kind: "contact", JID: chat})
	db.AddMember(ctx, b.ID, Member{Kind: "contact", JID: chat})
	f := filepath.Join(filepath.Dir(p), "media", "keep.jpg")
	os.MkdirAll(filepath.Dir(f), 0o700)
	os.WriteFile(f, []byte("abc"), 0o600)
	mediaMsg(t, db, chat, "m1", f, time.Now())
	orphaned, err := db.RemoveMember(ctx, a.ID, chat)
	if err != nil || orphaned {
		t.Fatalf("orphaned=%v err=%v", orphaned, err)
	}
	if _, err := os.Stat(f); err != nil {
		t.Fatalf("media must stay: %v", err)
	}
	if h, _ := db.History(ctx, chat, time.Time{}, 10); len(h) != 1 {
		t.Fatalf("messages must stay: %v", h)
	}
}

func TestMembershipIndex_Sorted(t *testing.T) {
	db, _ := openTemp(t)
	a := mkProject(t, db, "A")
	b := mkProject(t, db, "B")
	db.AddMember(ctx, a.ID, Member{Kind: "contact", JID: "x"})
	db.AddMember(ctx, b.ID, Member{Kind: "contact", JID: "x"})
	idx, _ := db.MembershipIndex(ctx)
	got := idx["x"]
	want := []string{a.ID, b.ID}
	sort.Strings(want)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v want %v", got, want)
	}
}
