package store

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/furkanmeclis/pigeonhole/sidecar/internal/model"
)

const chat = "1@s.whatsapp.net"

func text(id string, ts time.Time, s string) model.Event {
	return model.Event{ID: id, Chat: chat, Sender: chat, TS: ts, Type: "text", Text: s}
}

func TestSaveMessage_UpsertAndRoundTrip(t *testing.T) {
	db, _ := openTemp(t)
	ts := time.Now().Truncate(time.Millisecond)
	e := model.Event{ID: "m1", Chat: chat, Sender: "2@s.whatsapp.net", FromMe: true, TS: ts, Type: "image", Text: "hi",
		Media:  &model.Media{Kind: "image", Mime: "image/png", Size: 9, Caption: "cap", Path: "/x/y.png"},
		Quoted: &model.Quoted{ID: "q", Text: "qt", Sender: "s"}}
	if err := db.SaveMessage(ctx, e); err != nil {
		t.Fatal(err)
	}
	if err := db.SaveMessage(ctx, e); err != nil { // idempotent
		t.Fatal(err)
	}
	h, err := db.History(ctx, chat, time.Time{}, 10)
	if err != nil || len(h) != 1 {
		t.Fatalf("h=%v err=%v", h, err)
	}
	g := h[0]
	if g.ID != "m1" || !g.FromMe || !g.TS.Equal(ts) || g.Sender != e.Sender || g.Media == nil || !reflect.DeepEqual(g.Media, e.Media) ||
		g.Quoted == nil || *g.Quoted != *e.Quoted || g.Text != "hi" {
		t.Fatalf("got %+v media=%+v", g, g.Media)
	}
}

func TestSaveMessage_Reaction(t *testing.T) {
	db, _ := openTemp(t)
	now := time.Now()
	db.SaveMessage(ctx, text("m1", now, "hello"))
	err := db.SaveMessage(ctx, model.Event{ID: "r1", Chat: chat, Sender: "3@s.whatsapp.net", TS: now.Add(time.Second),
		Type: "reaction", Reaction: &model.Reaction{TargetID: "m1", Emoji: "👍"}})
	if err != nil {
		t.Fatal(err)
	}
	h, _ := db.History(ctx, chat, time.Time{}, 10)
	if len(h) != 2 || h[1].Type != "reaction" || h[1].Reaction == nil || h[1].Reaction.TargetID != "m1" || h[1].Reaction.Emoji != "👍" || h[0].Text != "hello" {
		t.Fatalf("h=%+v", h)
	}
}

func TestSaveMessage_EditUpdatesTarget(t *testing.T) {
	db, _ := openTemp(t)
	now := time.Now()
	db.SaveMessage(ctx, text("m1", now, "old"))
	if err := db.SaveMessage(ctx, model.Event{ID: "m1", Chat: chat, Sender: chat, TS: now.Add(time.Minute), Type: "edit", Text: "new", Edited: true}); err != nil {
		t.Fatal(err)
	}
	h, _ := db.History(ctx, chat, time.Time{}, 10)
	if len(h) != 1 || h[0].Text != "new" || !h[0].Edited || h[0].Type != "text" || !h[0].TS.Equal(now.Truncate(time.Millisecond)) {
		t.Fatalf("h=%+v", h)
	}
	// edit of unknown target is kept as its own row
	if err := db.SaveMessage(ctx, model.Event{ID: "ghost", Chat: chat, Sender: chat, TS: now, Type: "edit", Text: "x", Edited: true}); err != nil {
		t.Fatal(err)
	}
	h, _ = db.History(ctx, chat, time.Time{}, 10)
	if len(h) != 2 {
		t.Fatalf("orphan edit must be stored: %+v", h)
	}
}

func TestSaveMessage_RevokeClearsText(t *testing.T) {
	db, p := openTemp(t)
	now := time.Now()
	f := filepath.Join(filepath.Dir(p), "media", "r.jpg")
	os.MkdirAll(filepath.Dir(f), 0o700)
	os.WriteFile(f, []byte("x"), 0o600)
	db.SaveMessage(ctx, model.Event{ID: "m1", Chat: chat, Sender: chat, TS: now, Type: "image", Text: "secret",
		Media: &model.Media{Kind: "image", Caption: "secret cap", Path: f}})
	if err := db.SaveMessage(ctx, model.Event{ID: "m1", Chat: chat, Sender: chat, TS: now.Add(time.Second), Type: "revoke", Revoked: true}); err != nil {
		t.Fatal(err)
	}
	h, _ := db.History(ctx, chat, time.Time{}, 10)
	if len(h) != 1 || !h[0].Revoked || h[0].Text != "" || h[0].Media == nil || h[0].Media.Caption != "" {
		t.Fatalf("h=%+v", h)
	}
	if _, err := os.Stat(f); !os.IsNotExist(err) {
		t.Fatalf("revoked media file must be deleted: %v", err)
	}
	// late duplicate of original must not resurrect text
	db.SaveMessage(ctx, text("m1", now, "secret"))
	h, _ = db.History(ctx, chat, time.Time{}, 10)
	if h[0].Text != "" || !h[0].Revoked {
		t.Fatalf("resurrected: %+v", h[0])
	}
	// revoke of unknown target stored as own row
	db.SaveMessage(ctx, model.Event{ID: "zz", Chat: chat, Sender: chat, TS: now, Type: "revoke", Revoked: true})
	h, _ = db.History(ctx, chat, time.Time{}, 10)
	if len(h) != 2 {
		t.Fatalf("orphan revoke must be stored: %+v", h)
	}
}

func TestHistory_BeforeAndLimit(t *testing.T) {
	db, _ := openTemp(t)
	base := time.Now().Add(-time.Hour).Truncate(time.Millisecond)
	for i := 0; i < 5; i++ {
		db.SaveMessage(ctx, text(string(rune('a'+i)), base.Add(time.Duration(i)*time.Minute), "t"))
	}
	db.SaveMessage(ctx, model.Event{ID: "o", Chat: "other", TS: base, Type: "text"})
	h, err := db.History(ctx, chat, time.Time{}, 3)
	if err != nil || len(h) != 3 || h[0].ID != "c" || h[2].ID != "e" {
		t.Fatalf("latest 3 ascending: %+v err=%v", h, err)
	}
	h, _ = db.History(ctx, chat, base.Add(3*time.Minute), 10)
	if len(h) != 3 || h[0].ID != "a" || h[2].ID != "c" {
		t.Fatalf("before: %+v", h)
	}
	h, _ = db.History(ctx, chat, time.Time{}, 0)
	if len(h) != 5 {
		t.Fatalf("default limit: %d", len(h))
	}
}

func TestRetain_30d90d(t *testing.T) {
	db, p := openTemp(t)
	now := time.Now()
	f := filepath.Join(filepath.Dir(p), "media", "old.jpg")
	os.MkdirAll(filepath.Dir(f), 0o700)
	os.WriteFile(f, []byte("x"), 0o600)
	db.SaveMessage(ctx, model.Event{ID: "old", Chat: chat, TS: now.Add(-31 * 24 * time.Hour), Type: "image", Media: &model.Media{Kind: "image", Path: f}})
	db.SaveMessage(ctx, text("new", now.Add(-29*24*time.Hour), "keep"))
	db.Audit(ctx, Entry{TS: now.Add(-91 * 24 * time.Hour), Actor: "a", Action: "old"})
	db.Audit(ctx, Entry{TS: now.Add(-89 * 24 * time.Hour), Actor: "a", Action: "new"})
	if err := db.Retain(ctx, now); err != nil {
		t.Fatal(err)
	}
	h, _ := db.History(ctx, chat, time.Time{}, 10)
	if len(h) != 1 || h[0].ID != "new" {
		t.Fatalf("h=%+v", h)
	}
	if _, err := os.Stat(f); !os.IsNotExist(err) {
		t.Fatalf("old media must be gone: %v", err)
	}
	a, _ := db.ListAudit(ctx, AuditFilter{})
	if len(a) != 1 || a[0].Action != "new" {
		t.Fatalf("audit=%+v", a)
	}
	if v, _, _ := db.GetSetting(ctx, "retention_running"); v != "0" {
		t.Fatalf("flag must be reset, got %q", v)
	}
	// audit is protected again
	if _, err := db.W.Exec(`DELETE FROM audit`); err == nil {
		t.Fatal("audit delete must be blocked after retention")
	}
}

func TestRetain_CustomDays(t *testing.T) {
	db, _ := openTemp(t)
	now := time.Now()
	db.SetSetting(ctx, "retention_messages_days", "1")
	db.SetSetting(ctx, "retention_audit_days", "garbage") // falls back to 90
	db.SaveMessage(ctx, text("a", now.Add(-48*time.Hour), "x"))
	db.SaveMessage(ctx, text("b", now.Add(-time.Hour), "y"))
	db.Audit(ctx, Entry{TS: now.Add(-60 * 24 * time.Hour), Actor: "a", Action: "x"})
	if err := db.Retain(ctx, now); err != nil {
		t.Fatal(err)
	}
	h, _ := db.History(ctx, chat, time.Time{}, 10)
	if len(h) != 1 || h[0].ID != "b" {
		t.Fatalf("h=%+v", h)
	}
	if a, _ := db.ListAudit(ctx, AuditFilter{}); len(a) != 1 {
		t.Fatalf("audit=%+v", a)
	}
}

func TestHistorySinceAndOldest(t *testing.T) {
	db, _ := openTemp(t)
	if _, ok, err := db.OldestMessage(ctx, chat); ok || err != nil {
		t.Fatal(ok, err)
	}
	base := time.Now().Add(-10 * 24 * time.Hour).Truncate(time.Millisecond)
	for i := 0; i < 10; i++ {
		if err := db.SaveMessage(ctx, text(string(rune('a'+i)), base.Add(time.Duration(i)*24*time.Hour), "x")); err != nil {
			t.Fatal(err)
		}
	}
	o, ok, err := db.OldestMessage(ctx, chat)
	if err != nil || !ok || o.ID != "a" {
		t.Fatal(o.ID, ok, err)
	}
	h, err := db.HistoryRange(ctx, chat, base.Add(7*24*time.Hour), time.Time{}, 100)
	if err != nil || len(h) != 3 || h[0].ID != "h" || h[2].ID != "j" {
		t.Fatalf("%d %v", len(h), err)
	}
	// since and before together; limit keeps the newest
	h, _ = db.HistoryRange(ctx, chat, base.Add(2*24*time.Hour), base.Add(9*24*time.Hour), 2)
	if len(h) != 2 || h[0].ID != "h" || h[1].ID != "i" {
		t.Fatalf("%+v", h)
	}
}
