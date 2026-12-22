package store

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/furkanmeclis/pigeonhole/sidecar/internal/model"
)

func TestSetSetting_ReservedKeyRejected(t *testing.T) {
	db, _ := openTemp(t)
	if err := db.SetSetting(ctx, "retention_running", "1"); err == nil {
		t.Fatal("reserved key must be rejected")
	}
	if _, err := db.W.Exec(`DELETE FROM audit`); err != nil {
		t.Log("audit still protected:", err)
	}
}

func TestRetain_HugeDaysFallsBack(t *testing.T) {
	db, _ := openTemp(t)
	now := time.Now()
	db.SetSetting(ctx, "retention_messages_days", "9223372036854775")
	db.SaveMessage(ctx, text("old", now.Add(-40*24*time.Hour), "x"))
	db.SaveMessage(ctx, text("new", now.Add(-time.Hour), "y"))
	if err := db.Retain(ctx, now); err != nil {
		t.Fatal(err)
	}
	h, _ := db.History(ctx, chat, time.Time{}, 10)
	if len(h) != 1 || h[0].ID != "new" {
		t.Fatalf("overflow must fall back to 30d default: %+v", h)
	}
}

func TestSaveMessage_ReplayAfterEditKeepsEditedText(t *testing.T) {
	db, _ := openTemp(t)
	now := time.Now()
	orig := model.Event{ID: "m1", Chat: chat, Sender: chat, TS: now, Type: "image", Text: "old",
		Media: &model.Media{Kind: "image", Caption: "old"}}
	db.SaveMessage(ctx, orig)
	db.SaveMessage(ctx, model.Event{ID: "m1", Chat: chat, Sender: chat, TS: now, Type: "edit", Text: "new", Edited: true})
	db.SaveMessage(ctx, orig) // replay
	h, _ := db.History(ctx, chat, time.Time{}, 10)
	if len(h) != 1 || h[0].Text != "new" || h[0].Media.Caption != "new" || !h[0].Edited {
		t.Fatalf("replay overwrote edit: %+v", h[0])
	}
}

func TestRemoveFiles_OutsideMediaDirNotDeleted(t *testing.T) {
	db, p := openTemp(t)
	outside := filepath.Join(filepath.Dir(p), "precious.txt")
	os.WriteFile(outside, []byte("x"), 0o600)
	traversal := filepath.Join(filepath.Dir(p), "media", "..", "precious.txt")
	sibling := filepath.Join(filepath.Dir(p), "media-evil", "a")
	err := db.removeFiles([]string{outside, traversal, sibling, "relative.jpg"})
	if err == nil {
		t.Fatal("must report skipped paths")
	}
	if _, e := os.Stat(outside); e != nil {
		t.Fatalf("file outside media dir was deleted: %v", e)
	}
	// end to end via Retain
	a := mkProject(t, db, "A")
	db.AddMember(ctx, a.ID, Member{Kind: "contact", JID: chat})
	mediaMsg(t, db, chat, "m1", outside, time.Now().Add(-40*24*time.Hour))
	if err := db.Retain(ctx, time.Now()); err == nil {
		t.Fatal("Retain must report refused path")
	}
	if _, e := os.Stat(outside); e != nil {
		t.Fatalf("Retain deleted file outside media: %v", e)
	}
}

func TestAddMember_ReAddKeepsExistingNames(t *testing.T) {
	db, _ := openTemp(t)
	a := mkProject(t, db, "A")
	db.AddMember(ctx, a.ID, Member{Kind: "contact", JID: "x", PN: "905@s.whatsapp.net", DisplayName: "Ann"})
	db.AddMember(ctx, a.ID, Member{Kind: "contact", JID: "x"})
	ms, _ := db.ListMembers(ctx, a.ID)
	if len(ms) != 1 || ms[0].PN != "905@s.whatsapp.net" || ms[0].DisplayName != "Ann" {
		t.Fatalf("%+v", ms)
	}
	db.AddMember(ctx, a.ID, Member{Kind: "contact", JID: "x", PN: "906@s.whatsapp.net", DisplayName: "Bob"})
	ms, _ = db.ListMembers(ctx, a.ID)
	if ms[0].PN != "906@s.whatsapp.net" || ms[0].DisplayName != "Bob" {
		t.Fatalf("non-empty must overwrite: %+v", ms)
	}
}
