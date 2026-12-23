package store

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/furkanmeclis/pigeonhole/sidecar/internal/model"
)

func ids(evs []model.Event) string {
	var s []string
	for _, e := range evs {
		s = append(s, e.ID)
	}
	return strings.Join(s, ",")
}

func TestReplay_RowCursorAndTime(t *testing.T) {
	db, _ := openTemp(t)
	const other = "2@s.whatsapp.net"
	base := time.Now().Add(-time.Hour).Truncate(time.Millisecond)
	save := func(id, c string, sec int) {
		t.Helper()
		ev := model.Event{ID: id, Chat: c, Sender: c, TS: base.Add(time.Duration(sec) * time.Second), Type: "text"}
		if err := db.SaveMessage(ctx, ev); err != nil {
			t.Fatal(err)
		}
	}
	save("a", chat, 0)
	save("b", chat, 1)
	save("c", chat, 1)
	save("o", other, 2)
	save("d", chat, 3)

	row, err := db.MessageRowID(ctx, "b", []string{chat})
	if err != nil || row == 0 {
		t.Fatalf("row b: %d %v", row, err)
	}
	if _, err := db.MessageRowID(ctx, "o", []string{chat}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("other chat id must be not found, got %v", err)
	}
	if _, err := db.MessageRowID(ctx, "a", nil); !errors.Is(err, ErrNotFound) {
		t.Fatalf("no chats: %v", err)
	}
	evs, more, err := db.MessagesAfterRow(ctx, []string{chat}, row, 10)
	if err != nil || more || ids(evs) != "c,d" {
		t.Fatalf("after b: %s more=%v err=%v", ids(evs), more, err)
	}
	// Timestamp form: everything strictly after the instant, in time order.
	evs, _, _ = db.MessagesAfterTime(ctx, []string{chat, other}, base.Add(time.Second), 10)
	if ids(evs) != "o,d" {
		t.Fatalf("after ts: %s", ids(evs))
	}
	// Capped: the newest `limit`, ascending, with more=true.
	evs, more, _ = db.MessagesAfterRow(ctx, []string{chat}, 0, 2)
	if !more || ids(evs) != "c,d" {
		t.Fatalf("capped: %s more=%v", ids(evs), more)
	}
	if evs, _, _ := db.MessagesAfterRow(ctx, nil, 0, 10); len(evs) != 0 {
		t.Fatal("no chats must return nothing")
	}
	if d := db.MessageRetention(ctx); d != 30*24*time.Hour {
		t.Fatalf("retention %v", d)
	}
}

// A message stored after the cursor but carrying an older WhatsApp timestamp (late delivery,
// offline sender) must still be replayed from an id cursor.
func TestReplay_LateArrivalAfterIDCursor(t *testing.T) {
	db, _ := openTemp(t)
	now := time.Now().Truncate(time.Millisecond)
	if err := db.SaveMessage(ctx, text("cur", now, "cursor")); err != nil {
		t.Fatal(err)
	}
	if err := db.SaveMessage(ctx, text("late", now.Add(-10*time.Minute), "older ts, stored later")); err != nil {
		t.Fatal(err)
	}
	row, err := db.MessageRowID(ctx, "cur", []string{chat})
	if err != nil {
		t.Fatal(err)
	}
	evs, _, err := db.MessagesAfterRow(ctx, []string{chat}, row, 10)
	if err != nil || ids(evs) != "late" {
		t.Fatalf("got %s %v", ids(evs), err)
	}
}

// Upserts (re-delivery, edits) must keep a row's rowid, or id cursors would move.
func TestReplay_UpsertKeepsRowID(t *testing.T) {
	db, _ := openTemp(t)
	now := time.Now().Truncate(time.Millisecond)
	if err := db.SaveMessage(ctx, text("m", now, "v1")); err != nil {
		t.Fatal(err)
	}
	r1, _ := db.MessageRowID(ctx, "m", []string{chat})
	if err := db.SaveMessage(ctx, text("n", now, "other")); err != nil {
		t.Fatal(err)
	}
	if err := db.SaveMessage(ctx, text("m", now, "v2")); err != nil {
		t.Fatal(err)
	}
	if err := db.SaveMessage(ctx, model.Event{ID: "m", Chat: chat, Sender: chat, Type: "edit", Text: "v3", TS: now}); err != nil {
		t.Fatal(err)
	}
	r2, _ := db.MessageRowID(ctx, "m", []string{chat})
	if r1 != r2 {
		t.Fatalf("rowid changed %d -> %d", r1, r2)
	}
}
