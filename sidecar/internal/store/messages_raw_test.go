package store

import (
	"bytes"
	"errors"
	"testing"
	"time"

	"github.com/furkanmeclis/pigeonhole/sidecar/internal/model"
)

func TestSaveMessage_MediaRawPersisted(t *testing.T) {
	db, _ := openTemp(t)
	now := time.Now()
	raw := []byte{0x0a, 0x01, 0x02}
	e := model.Event{ID: "m1", Chat: chat, Sender: chat, TS: now, Type: "image",
		Media: &model.Media{Kind: "image", Mime: "image/jpeg", Raw: raw}}
	if err := db.SaveMessage(ctx, e); err != nil {
		t.Fatal(err)
	}
	h, err := db.History(ctx, chat, time.Time{}, 10)
	if err != nil || len(h) != 1 || h[0].Media == nil || !bytes.Equal(h[0].Media.Raw, raw) {
		t.Fatalf("raw not round-tripped: %+v err=%v", h, err)
	}
	// re-upsert without raw keeps the stored raw
	e.Media = &model.Media{Kind: "image", Mime: "image/jpeg"}
	if err := db.SaveMessage(ctx, e); err != nil {
		t.Fatal(err)
	}
	h, _ = db.History(ctx, chat, time.Time{}, 10)
	if !bytes.Equal(h[0].Media.Raw, raw) {
		t.Fatalf("raw lost on upsert: %x", h[0].Media.Raw)
	}
	// revoke clears raw (no way to re-download revoked media)
	if err := db.SaveMessage(ctx, model.Event{ID: "m1", Chat: chat, Sender: chat, TS: now, Type: "revoke", Revoked: true}); err != nil {
		t.Fatal(err)
	}
	got, err := db.MessageByID(ctx, "m1")
	if err != nil || got.Media == nil || len(got.Media.Raw) != 0 {
		t.Fatalf("raw must be cleared on revoke: %+v err=%v", got.Media, err)
	}
	// late duplicate with raw must not resurrect it
	e.Media.Raw = raw
	db.SaveMessage(ctx, e)
	got, _ = db.MessageByID(ctx, "m1")
	if got.Media == nil || len(got.Media.Raw) != 0 {
		t.Fatalf("raw resurrected after revoke: %+v", got.Media)
	}
}

func TestMessageByID(t *testing.T) {
	db, _ := openTemp(t)
	if _, err := db.MessageByID(ctx, "nope"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
	now := time.Now().Truncate(time.Millisecond)
	db.SaveMessage(ctx, model.Event{ID: "X", Chat: "a@s.whatsapp.net", Sender: "a@s.whatsapp.net", TS: now, Type: "text", Text: "old"})
	db.SaveMessage(ctx, model.Event{ID: "X", Chat: "b@s.whatsapp.net", Sender: "b@s.whatsapp.net", TS: now.Add(time.Minute), Type: "text", Text: "new",
		Quoted: &model.Quoted{ID: "q", Text: "qt", Sender: "s"}})
	got, err := db.MessageByID(ctx, "X")
	if err != nil || got.Chat != "b@s.whatsapp.net" || got.Text != "new" || got.Quoted == nil || got.Quoted.ID != "q" || !got.TS.Equal(now.Add(time.Minute)) {
		t.Fatalf("got %+v err=%v", got, err)
	}
}

func TestSetMediaPath(t *testing.T) {
	db, _ := openTemp(t)
	now := time.Now()
	if err := db.SetMediaPath(ctx, chat, "m1", "/x/y.jpg"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("want ErrNotFound for missing row, got %v", err)
	}
	db.SaveMessage(ctx, model.Event{ID: "m1", Chat: chat, Sender: chat, TS: now, Type: "image", Media: &model.Media{Kind: "image"}})
	if err := db.SetMediaPath(ctx, chat, "m1", "/x/y.jpg"); err != nil {
		t.Fatal(err)
	}
	got, _ := db.MessageByID(ctx, "m1")
	if got.Media == nil || got.Media.Path != "/x/y.jpg" {
		t.Fatalf("path not set: %+v", got.Media)
	}
	// revoked rows never get a path
	db.SaveMessage(ctx, model.Event{ID: "m1", Chat: chat, Sender: chat, TS: now, Type: "revoke", Revoked: true})
	if err := db.SetMediaPath(ctx, chat, "m1", "/x/z.jpg"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("want ErrNotFound for revoked row, got %v", err)
	}
}

func TestSaveMessage_MutationKeepsSender(t *testing.T) {
	db, _ := openTemp(t)
	now := time.Now()
	const group = "120363000@g.us"
	const author = "111@s.whatsapp.net"
	const admin = "999@s.whatsapp.net"
	db.SaveMessage(ctx, model.Event{ID: "m1", Chat: group, Sender: author, TS: now, Type: "text", Text: "hi"})
	db.SaveMessage(ctx, model.Event{ID: "m2", Chat: group, Sender: author, TS: now, Type: "text", Text: "yo"})
	// Mutations by someone else (admin status is not known to the store) are ignored.
	if err := db.SaveMessage(ctx, model.Event{ID: "m1", Chat: group, Sender: admin, TS: now, Type: "revoke", Revoked: true}); !errors.Is(err, ErrIgnored) {
		t.Fatalf("err=%v", err)
	}
	if err := db.SaveMessage(ctx, model.Event{ID: "m2", Chat: group, Sender: admin, TS: now, Type: "edit", Text: "x", Edited: true}); !errors.Is(err, ErrIgnored) {
		t.Fatalf("err=%v", err)
	}
	// The author's own edit keeps the sender too.
	if err := db.SaveMessage(ctx, model.Event{ID: "m2", Chat: group, Sender: author, TS: now, Type: "edit", Text: "x", Edited: true}); err != nil {
		t.Fatal(err)
	}
	h, _ := db.History(ctx, group, time.Time{}, 10)
	for _, e := range h {
		if e.Sender != author {
			t.Fatalf("%s sender overwritten: %q", e.ID, e.Sender)
		}
	}
}
