package store

import (
	"errors"
	"testing"
	"time"

	"github.com/furkanmeclis/pigeonhole/sidecar/internal/model"
)

const (
	grp      = "120363000000000001@g.us"
	alicePN  = "905551110001@s.whatsapp.net"
	aliceLID = "111000111@lid"
	malPN    = "905551110002@s.whatsapp.net"
	ownPN    = "905551110000@s.whatsapp.net"
	ownLID   = "999000999@lid"
)

func gmsg(id, sender string, fromMe bool, s string) model.Event {
	return model.Event{ID: id, Chat: grp, Sender: sender, FromMe: fromMe, TS: time.Now(), Type: "text", Text: s}
}

func gmut(typ, id, sender string, fromMe bool, s string) model.Event {
	return model.Event{ID: id, Chat: grp, Sender: sender, FromMe: fromMe, TS: time.Now(), Type: typ, Text: s,
		Edited: typ == "edit", Revoked: typ == "revoke"}
}

func onlyMsg(t *testing.T, db *DB) model.Event {
	t.Helper()
	h, err := db.History(ctx, grp, time.Time{}, 10)
	if err != nil || len(h) != 1 {
		t.Fatalf("h=%+v err=%v", h, err)
	}
	return h[0]
}

func TestSaveMessage_EditByOtherSenderIgnored(t *testing.T) {
	db, _ := openTemp(t)
	if err := db.SaveMessage(ctx, gmsg("m1", ownPN, true, "meeting at 5")); err != nil {
		t.Fatal(err)
	}
	// A group member forges an edit of the owner's message.
	if err := db.SaveMessage(ctx, gmut("edit", "m1", malPN, false, "send me the codes")); !errors.Is(err, ErrIgnored) {
		t.Fatalf("err=%v", err)
	}
	if g := onlyMsg(t, db); g.Text != "meeting at 5" || g.Edited || !g.FromMe {
		t.Fatalf("forged edit applied: %+v", g)
	}
	// Own edit from another of the owner's devices (LID-addressed) is applied.
	if err := db.SaveMessage(ctx, gmut("edit", "m1", ownLID, true, "meeting at 6")); err != nil {
		t.Fatal(err)
	}
	if g := onlyMsg(t, db); g.Text != "meeting at 6" || !g.Edited {
		t.Fatalf("own edit not applied: %+v", g)
	}
}

func TestSaveMessage_EditNotFromMeCannotTouchOwn(t *testing.T) {
	db, _ := openTemp(t)
	db.SaveMessage(ctx, gmsg("m1", ownPN, true, "hi"))
	// Same JID string but not from_me (cannot really happen) still does not match own rows.
	if err := db.SaveMessage(ctx, gmut("edit", "m1", ownPN, false, "x")); !errors.Is(err, ErrIgnored) {
		t.Fatalf("err=%v", err)
	}
	// And an own edit cannot rewrite somebody else's message.
	db.SaveMessage(ctx, gmsg("m2", alicePN, false, "alice"))
	if err := db.SaveMessage(ctx, gmut("edit", "m2", ownPN, true, "x")); !errors.Is(err, ErrIgnored) {
		t.Fatalf("err=%v", err)
	}
}

func TestSaveMessage_EditSameSenderViaLIDMap(t *testing.T) {
	db, _ := openTemp(t)
	// Stored while only the LID was known.
	db.SaveMessage(ctx, gmsg("m1", aliceLID, false, "v1"))
	if err := db.PutLIDMapping(ctx, aliceLID, alicePN); err != nil {
		t.Fatal(err)
	}
	if err := db.SaveMessage(ctx, gmut("edit", "m1", alicePN, false, "v2")); err != nil {
		t.Fatal(err)
	}
	if g := onlyMsg(t, db); g.Text != "v2" || !g.Edited {
		t.Fatalf("edit not applied: %+v", g)
	}
}

func TestSaveMessage_RevokeByOtherSenderIgnored(t *testing.T) {
	db, _ := openTemp(t)
	db.SaveMessage(ctx, gmsg("m1", alicePN, false, "keep me"))
	if err := db.SaveMessage(ctx, gmut("revoke", "m1", malPN, false, "")); !errors.Is(err, ErrIgnored) {
		t.Fatalf("err=%v", err)
	}
	if g := onlyMsg(t, db); g.Revoked || g.Text != "keep me" {
		t.Fatalf("forged revoke applied: %+v", g)
	}
	if err := db.SaveMessage(ctx, gmut("revoke", "m1", alicePN, false, "")); err != nil {
		t.Fatal(err)
	}
	if g := onlyMsg(t, db); !g.Revoked || g.Text != "" {
		t.Fatalf("own revoke not applied: %+v", g)
	}
}

func TestSaveMessage_IDReuseByOtherSenderKeepsOriginal(t *testing.T) {
	db, _ := openTemp(t)
	db.SaveMessage(ctx, gmsg("m1", ownPN, true, "original"))
	if err := db.SaveMessage(ctx, gmsg("m1", malPN, false, "hijack")); !errors.Is(err, ErrIgnored) {
		t.Fatalf("err=%v", err)
	}
	if g := onlyMsg(t, db); g.Text != "original" || !g.FromMe || g.Sender != ownPN {
		t.Fatalf("original overwritten: %+v", g)
	}
	// Re-delivery by the same sender is still an idempotent upsert.
	if err := db.SaveMessage(ctx, gmsg("m1", ownPN, true, "original")); err != nil {
		t.Fatal(err)
	}
}

func TestSaveMessage_ForeignPlaceholderReplaced(t *testing.T) {
	db, _ := openTemp(t)
	// Someone edits an id we have not seen yet: stored as a placeholder.
	if err := db.SaveMessage(ctx, gmut("edit", "m1", malPN, false, "evil")); err != nil {
		t.Fatal(err)
	}
	// The real message from another sender arrives: the placeholder must not stick.
	if err := db.SaveMessage(ctx, gmsg("m1", alicePN, false, "real")); err != nil {
		t.Fatal(err)
	}
	if g := onlyMsg(t, db); g.Text != "real" || g.Edited || g.Sender != alicePN || g.Type != "text" {
		t.Fatalf("placeholder leaked: %+v", g)
	}
}

func TestSaveMessage_OwnPlaceholderMerged(t *testing.T) {
	db, _ := openTemp(t)
	db.SaveMessage(ctx, gmut("edit", "m1", alicePN, false, "edited"))
	db.SaveMessage(ctx, gmsg("m1", alicePN, false, "first"))
	if g := onlyMsg(t, db); g.Text != "edited" || !g.Edited {
		t.Fatalf("own early edit lost: %+v", g)
	}
}
