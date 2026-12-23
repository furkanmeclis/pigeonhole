package store

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/furkanmeclis/pigeonhole/sidecar/internal/model"
)

func voiceMsg(t *testing.T, db *DB, id string, ts time.Time) {
	t.Helper()
	if err := db.SaveMessage(ctx, model.Event{ID: id, Chat: chat, Sender: chat, TS: ts, Type: "audio",
		Media: &model.Media{Kind: "voice", Mime: "audio/ogg", Size: 10}}); err != nil {
		t.Fatal(err)
	}
}

func mkKeyframeDir(t *testing.T, p, name string) string {
	t.Helper()
	d := filepath.Join(filepath.Dir(p), "media", "kf", name)
	if err := os.MkdirAll(d, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(d, "01.jpg"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	return d
}

func TestTranscripts_PendingThenDone(t *testing.T) {
	db, _ := openTemp(t)
	now := time.Now()
	voiceMsg(t, db, "v1", now)
	created, err := db.PutTranscriptPending(ctx, chat, "v1", "audio", now)
	if err != nil || !created {
		t.Fatalf("created=%v err=%v", created, err)
	}
	if created, err = db.PutTranscriptPending(ctx, chat, "v1", "audio", now); err != nil || created {
		t.Fatalf("second put: created=%v err=%v", created, err)
	}
	if _, ok, err := db.Transcript(ctx, chat, "v1"); ok || err != nil {
		t.Fatalf("pending must read as absent: ok=%v err=%v", ok, err)
	}
	keys, err := db.PendingTranscripts(ctx)
	if err != nil || len(keys) != 1 || keys[0] != (TranscriptKey{Chat: chat, ID: "v1", Kind: "audio"}) {
		t.Fatalf("pending=%+v err=%v", keys, err)
	}
	want := model.Transcript{Status: "done", Text: "Merhaba", Languages: []string{"tr"}, Model: "base", DurationS: 2}
	if err := db.FinishTranscript(ctx, chat, "v1", want, "", now); err != nil {
		t.Fatal(err)
	}
	got, ok, err := db.Transcript(ctx, chat, "v1")
	if err != nil || !ok || !reflect.DeepEqual(got, want) {
		t.Fatalf("got=%+v ok=%v err=%v", got, ok, err)
	}
	if keys, _ := db.PendingTranscripts(ctx); len(keys) != 0 {
		t.Fatalf("no pending expected: %+v", keys)
	}
	// SetTranscriptPending forces it back
	if err := db.SetTranscriptPending(ctx, chat, "v1", "audio", now); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := db.Transcript(ctx, chat, "v1"); ok {
		t.Fatal("must be pending again")
	}
	// on a message that does not exist: no row
	if created, err := db.PutTranscriptPending(ctx, chat, "nope", "audio", now); err == nil && created {
		t.Fatal("pending row for an unknown message must not be created")
	}
}

func TestTranscripts_HistoryAttachesDone(t *testing.T) {
	db, _ := openTemp(t)
	now := time.Now().Add(-time.Minute)
	voiceMsg(t, db, "v1", now)
	voiceMsg(t, db, "v2", now.Add(time.Second))
	voiceMsg(t, db, "v3", now.Add(2*time.Second))
	db.PutTranscriptPending(ctx, chat, "v1", "audio", now)
	db.PutTranscriptPending(ctx, chat, "v2", "audio", now)
	db.PutTranscriptPending(ctx, chat, "v3", "audio", now)
	db.FinishTranscript(ctx, chat, "v1", model.Transcript{Status: "done", Text: "one"}, "", now)
	db.FinishTranscript(ctx, chat, "v2", model.Transcript{Status: "failed", Error: "timeout"}, "", now)
	check := func(where string, evs []model.Event) {
		t.Helper()
		if len(evs) != 3 {
			t.Fatalf("%s: %d events", where, len(evs))
		}
		for _, e := range evs {
			switch e.ID {
			case "v1":
				if e.Transcript == nil || e.Transcript.Text != "one" {
					t.Fatalf("%s v1: %+v", where, e.Transcript)
				}
			case "v2":
				if e.Transcript == nil || e.Transcript.Error != "timeout" {
					t.Fatalf("%s v2: %+v", where, e.Transcript)
				}
			case "v3":
				if e.Transcript != nil {
					t.Fatalf("%s v3 pending must be nil: %+v", where, e.Transcript)
				}
			}
		}
	}
	h, err := db.History(ctx, chat, time.Time{}, 10)
	if err != nil {
		t.Fatal(err)
	}
	check("History", h)
	a, _, err := db.MessagesAfterTime(ctx, []string{chat}, now.Add(-time.Hour), 10)
	if err != nil {
		t.Fatal(err)
	}
	check("MessagesAfterTime", a)
	a, _, err = db.MessagesAfterRow(ctx, []string{chat}, 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	check("MessagesAfterRow", a)
	e, err := db.MessageInChat(ctx, chat, "v1")
	if err != nil || e.Transcript == nil || e.Transcript.Text != "one" {
		t.Fatalf("MessageByID: %+v err=%v", e.Transcript, err)
	}
	if all, err := db.MessagesByID(ctx, "v1"); err != nil || len(all) != 1 || all[0].Transcript == nil {
		t.Fatalf("MessagesByID: %+v err=%v", all, err)
	}
	e, _ = db.MessageInChat(ctx, chat, "v3")
	if e.Transcript != nil {
		t.Fatalf("MessageByID pending: %+v", e.Transcript)
	}
	// a message without any transcript row keeps the 0.0.1 shape
	db.SaveMessage(ctx, text("t1", now, "hi"))
	e, _ = db.MessageInChat(ctx, chat, "t1")
	if e.Transcript != nil || e.Processing != nil {
		t.Fatalf("plain message: %+v", e)
	}
}

func TestTranscripts_RevokeDeletesTranscript(t *testing.T) {
	db, p := openTemp(t)
	now := time.Now()
	voiceMsg(t, db, "v1", now)
	kf := mkKeyframeDir(t, p, "v1.kf")
	db.PutTranscriptPending(ctx, chat, "v1", "video", now)
	if err := db.FinishTranscript(ctx, chat, "v1", model.Transcript{Status: "done", Text: "x"}, kf, now); err != nil {
		t.Fatal(err)
	}
	if err := db.SaveMessage(ctx, model.Event{ID: "v1", Chat: chat, Sender: chat, TS: now.Add(time.Second), Type: "revoke", Revoked: true}); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := db.Transcript(ctx, chat, "v1"); ok {
		t.Fatal("transcript must be gone after revoke")
	}
	var n int
	db.R.QueryRow(`SELECT COUNT(*) FROM transcripts`).Scan(&n)
	if n != 0 {
		t.Fatalf("rows left: %d", n)
	}
	if _, err := os.Stat(kf); !os.IsNotExist(err) {
		t.Fatalf("keyframe dir must be removed: %v", err)
	}
	// FinishTranscript on a revoked message stores nothing
	db.PutTranscriptPending(ctx, chat, "v1", "audio", now)
	if err := db.FinishTranscript(ctx, chat, "v1", model.Transcript{Status: "done", Text: "late"}, "", now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("finish on revoked: %v", err)
	}
	if _, ok, _ := db.Transcript(ctx, chat, "v1"); ok {
		t.Fatal("revoked message must not carry a transcript")
	}
}

func TestTranscripts_RetentionCascades(t *testing.T) {
	db, p := openTemp(t)
	now := time.Now()
	voiceMsg(t, db, "old", now.Add(-31*24*time.Hour))
	voiceMsg(t, db, "new", now.Add(-time.Hour))
	kf := mkKeyframeDir(t, p, "old.kf")
	for _, id := range []string{"old", "new"} {
		db.PutTranscriptPending(ctx, chat, id, "video", now)
	}
	db.FinishTranscript(ctx, chat, "old", model.Transcript{Status: "done", Text: "o"}, kf, now)
	db.FinishTranscript(ctx, chat, "new", model.Transcript{Status: "done", Text: "n"}, "", now)
	if err := db.Retain(ctx, now); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := db.Transcript(ctx, chat, "old"); ok {
		t.Fatal("old transcript must cascade")
	}
	if tr, ok, _ := db.Transcript(ctx, chat, "new"); !ok || tr.Text != "n" {
		t.Fatal("new transcript must stay")
	}
	if _, err := os.Stat(kf); !os.IsNotExist(err) {
		t.Fatalf("keyframe dir must be removed: %v", err)
	}
}

func TestTranscripts_RemoveMemberRemovesKeyframes(t *testing.T) {
	db, p := openTemp(t)
	now := time.Now()
	a := mkProject(t, db, "A")
	db.AddMember(ctx, a.ID, Member{Kind: "contact", JID: chat})
	voiceMsg(t, db, "v1", now)
	kf := mkKeyframeDir(t, p, "v1.kf")
	db.PutTranscriptPending(ctx, chat, "v1", "video", now)
	db.FinishTranscript(ctx, chat, "v1", model.Transcript{Status: "done"}, kf, now)
	if _, err := db.RemoveMember(ctx, a.ID, chat); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(kf); !os.IsNotExist(err) {
		t.Fatalf("keyframe dir must be removed: %v", err)
	}
}

func TestTranscripts_FinishOnMissingMessage(t *testing.T) {
	db, _ := openTemp(t)
	err := db.FinishTranscript(ctx, chat, "ghost", model.Transcript{Status: "done", Text: "x"}, "", time.Now())
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
	var n int
	db.R.QueryRow(`SELECT COUNT(*) FROM transcripts`).Scan(&n)
	if n != 0 {
		t.Fatalf("rows: %d", n)
	}
}

func TestTranscripts_KeyframeDirOutsideMediaNeverDeleted(t *testing.T) {
	db, _ := openTemp(t)
	now := time.Now()
	voiceMsg(t, db, "v1", now)
	outside := t.TempDir()
	db.PutTranscriptPending(ctx, chat, "v1", "video", now)
	db.FinishTranscript(ctx, chat, "v1", model.Transcript{Status: "done"}, outside, now)
	if err := db.DeleteTranscript(ctx, chat, "v1"); err == nil {
		t.Fatal("must report refused path")
	}
	if _, err := os.Stat(outside); err != nil {
		t.Fatalf("dir outside media was deleted: %v", err)
	}
	if _, ok, _ := db.Transcript(ctx, chat, "v1"); ok {
		t.Fatal("row must still be deleted")
	}
	// the media dir itself is never removed
	db.PutTranscriptPending(ctx, chat, "v1", "video", now)
	db.FinishTranscript(ctx, chat, "v1", model.Transcript{Status: "done"}, db.mediaDir, now)
	os.MkdirAll(db.mediaDir, 0o700)
	db.DeleteTranscript(ctx, chat, "v1")
	if _, err := os.Stat(db.mediaDir); err != nil {
		t.Fatalf("media dir itself was deleted: %v", err)
	}
}

func TestMessageInChat(t *testing.T) {
	db, _ := openTemp(t)
	now := time.Now()
	voiceMsg(t, db, "v1", now)
	db.SaveMessage(ctx, model.Event{ID: "v1", Chat: "other@s.whatsapp.net", TS: now.Add(time.Hour), Type: "text", Text: "x"})
	e, err := db.MessageInChat(ctx, chat, "v1")
	if err != nil || e.Chat != chat || e.Type != "audio" {
		t.Fatalf("%+v %v", e, err)
	}
	if _, err := db.MessageInChat(ctx, chat, "nope"); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
}

func TestTranscriptState(t *testing.T) {
	db, p := openTemp(t)
	now := time.Now()
	voiceMsg(t, db, "v1", now)
	if s, _, _, err := db.TranscriptState(ctx, chat, "v1"); s != "none" || err != nil {
		t.Fatalf("%s %v", s, err)
	}
	db.PutTranscriptPending(ctx, chat, "v1", "video", now)
	if s, _, _, _ := db.TranscriptState(ctx, chat, "v1"); s != "pending" {
		t.Fatal(s)
	}
	kf := mkKeyframeDir(t, p, "v1.kf")
	db.FinishTranscript(ctx, chat, "v1", model.Transcript{Status: "done", Text: "x"}, kf, now)
	s, tr, dir, err := db.TranscriptState(ctx, chat, "v1")
	if s != "done" || tr.Text != "x" || dir != kf || err != nil {
		t.Fatalf("%s %+v %s %v", s, tr, dir, err)
	}
}
