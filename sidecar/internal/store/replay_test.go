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

func TestReplay_PositionAndAfter(t *testing.T) {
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
	save("c", chat, 1) // same ts as b, later row
	save("o", other, 2)
	save("d", chat, 3)

	ts, row, err := db.MessagePosition(ctx, "b", []string{chat})
	if err != nil || !ts.Equal(base.Add(time.Second)) || row == 0 {
		t.Fatalf("pos b: %v %d %v", ts, row, err)
	}
	if _, _, err := db.MessagePosition(ctx, "o", []string{chat}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("other chat id must be not found, got %v", err)
	}
	if _, _, err := db.MessagePosition(ctx, "a", nil); !errors.Is(err, ErrNotFound) {
		t.Fatalf("no chats: %v", err)
	}

	evs, more, err := db.MessagesAfter(ctx, []string{chat}, ts, row, 10)
	if err != nil || more || ids(evs) != "c,d" {
		t.Fatalf("after b: %s more=%v err=%v", ids(evs), more, err)
	}
	// Timestamp form: everything strictly after the instant.
	evs, _, _ = db.MessagesAfter(ctx, []string{chat, other}, base.Add(time.Second), AfterAllRows, 10)
	if ids(evs) != "o,d" {
		t.Fatalf("after ts: %s", ids(evs))
	}
	// Capped: the newest `limit`, ascending, with more=true.
	evs, more, _ = db.MessagesAfter(ctx, []string{chat}, time.Time{}, 0, 2)
	if !more || ids(evs) != "c,d" {
		t.Fatalf("capped: %s more=%v", ids(evs), more)
	}
	if evs, _, _ := db.MessagesAfter(ctx, nil, time.Time{}, 0, 10); len(evs) != 0 {
		t.Fatal("no chats must return nothing")
	}
	if d := db.MessageRetention(ctx); d != 30*24*time.Hour {
		t.Fatalf("retention %v", d)
	}
}
