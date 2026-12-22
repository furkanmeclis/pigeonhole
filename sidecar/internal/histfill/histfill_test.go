package histfill

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"go.mau.fi/whatsmeow/types"

	"github.com/furkanmeclis/pigeonhole/sidecar/internal/model"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/store"
)

const chatS = "905321234567@s.whatsapp.net"

var chat = types.NewJID("905321234567", types.DefaultUserServer)

type req struct {
	chat   types.JID
	anchor *model.Event
	count  int
}

type fakeReq struct {
	mu   sync.Mutex
	reqs []req
	err  error
}

func (f *fakeReq) RequestHistory(_ context.Context, c types.JID, a *model.Event, n int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reqs = append(f.reqs, req{c, a, n})
	return f.err
}

type fakeStore struct {
	mu     sync.Mutex
	oldest map[string]model.Event
	audits []store.Entry
}

func (s *fakeStore) OldestMessage(_ context.Context, c string) (model.Event, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ev, ok := s.oldest[c]
	return ev, ok, nil
}

func (s *fakeStore) Audit(_ context.Context, e store.Entry) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.audits = append(s.audits, e)
	return nil
}

type fakeGate struct{}

func (fakeGate) Projects(_ context.Context, c types.JID) []string {
	if c == chat {
		return []string{"p1"}
	}
	return nil
}

type fakeHub struct {
	mu   sync.Mutex
	evs  []model.Event
	proj [][]string
}

func (h *fakeHub) Publish(ev model.Event, ps []string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.evs = append(h.evs, ev)
	h.proj = append(h.proj, ps)
}

type timers struct {
	fns     []func()
	stopped []bool
}

func (t *timers) after(_ time.Duration, f func()) func() bool {
	i := len(t.fns)
	t.fns = append(t.fns, f)
	t.stopped = append(t.stopped, false)
	return func() bool { t.stopped[i] = true; return true }
}

var now = time.Unix(1_800_000_000, 0)

func setup() (*Filler, *fakeReq, *fakeStore, *fakeHub, *timers) {
	r, s, h, tm := &fakeReq{}, &fakeStore{oldest: map[string]model.Event{}}, &fakeHub{}, &timers{}
	f := New(Deps{Req: r, Store: s, Gate: fakeGate{}, Hub: h, Now: func() time.Time { return now }, AfterFunc: tm.after})
	return f, r, s, h, tm
}

func TestStartAnchorsOnOldestAndFills(t *testing.T) {
	f, r, s, h, tm := setup()
	s.oldest[chatS] = model.Event{ID: "OLD", Chat: chatS, FromMe: true, TS: now.Add(-time.Hour)}
	st, err := f.Start(context.Background(), chat, now.Add(-7*24*time.Hour), "agent-a")
	if err != nil || st != Requested {
		t.Fatal(st, err)
	}
	if len(r.reqs) != 1 || r.reqs[0].anchor.ID != "OLD" || r.reqs[0].count != BatchSize {
		t.Fatalf("%+v", r.reqs)
	}
	if _, err := f.Start(context.Background(), chat, now, "agent-b"); !errors.Is(err, ErrBusy) {
		t.Fatal("second request for the same chat must be refused while one is in flight")
	}
	// the answer reaches back past since: done after one round
	s.oldest[chatS] = model.Event{ID: "OLDER", Chat: chatS, TS: now.Add(-8 * 24 * time.Hour)}
	f.Filled(context.Background(), map[string]int{chatS: 42, "other@s.whatsapp.net": 3})
	if len(h.evs) != 1 || h.evs[0].Type != "history_filled" || h.evs[0].History.Count != 42 || h.evs[0].Chat != chatS || h.evs[0].ID != "" {
		t.Fatalf("%+v", h.evs)
	}
	if h.proj[0][0] != "p1" || !tm.stopped[0] {
		t.Fatal("published to the chat's projects; timer stopped")
	}
	if len(s.audits) != 1 || s.audits[0].Detail != "count=42" || s.audits[0].Actor != "agent-a" {
		t.Fatalf("%+v", s.audits)
	}
	// a late timer of the finished round does nothing
	tm.fns[0]()
	if len(h.evs) != 1 {
		t.Fatal("late timer published")
	}
}

func TestMoreRoundsUntilSince(t *testing.T) {
	f, r, s, h, _ := setup()
	s.oldest[chatS] = model.Event{ID: "A", TS: now.Add(-time.Hour)}
	if _, err := f.Start(context.Background(), chat, now.Add(-7*24*time.Hour), "a"); err != nil {
		t.Fatal(err)
	}
	s.oldest[chatS] = model.Event{ID: "B", TS: now.Add(-24 * time.Hour)}
	f.Filled(context.Background(), map[string]int{chatS: 50})
	if len(r.reqs) != 2 || r.reqs[1].anchor.ID != "B" || len(h.evs) != 0 {
		t.Fatalf("second round expected: %+v %+v", r.reqs, h.evs)
	}
	f.Filled(context.Background(), map[string]int{chatS: 0}) // nothing older: done
	if len(h.evs) != 1 || h.evs[0].History.Count != 50 {
		t.Fatalf("%+v", h.evs)
	}
}

func TestRoundsAreCapped(t *testing.T) {
	f, r, s, h, _ := setup()
	s.oldest[chatS] = model.Event{ID: "A", TS: now.Add(-time.Minute)}
	f.Start(context.Background(), chat, now.Add(-30*24*time.Hour), "a")
	for i := 0; i < MaxRounds+2; i++ {
		f.Filled(context.Background(), map[string]int{chatS: 50})
	}
	if len(r.reqs) != MaxRounds || len(h.evs) != 1 || h.evs[0].History.Count != 50*MaxRounds {
		t.Fatalf("reqs=%d evs=%+v", len(r.reqs), h.evs)
	}
}

func TestTimeoutAndNoAnchor(t *testing.T) {
	f, r, s, h, tm := setup()
	if _, err := f.Start(context.Background(), chat, now.Add(-24*time.Hour), "a"); err != nil {
		t.Fatal(err)
	}
	if r.reqs[0].anchor != nil {
		t.Fatal("no stored message: no anchor")
	}
	tm.fns[0]()
	if len(h.evs) != 1 || h.evs[0].Type != "history_fill_failed" || h.evs[0].History.Reason != ReasonNoResponse {
		t.Fatalf("%+v", h.evs)
	}
	if s.audits[0].Result != "error" || s.audits[0].Detail != "reason=no_response" {
		t.Fatalf("%+v", s.audits)
	}
	// the chat is free again
	if _, err := f.Start(context.Background(), chat, now.Add(-24*time.Hour), "a"); err != nil {
		t.Fatal(err)
	}
}

func TestSendFailureAndAlreadyStored(t *testing.T) {
	f, r, s, h, _ := setup()
	r.err = ErrNotConnected
	if _, err := f.Start(context.Background(), chat, now.Add(-time.Hour), "a"); !errors.Is(err, ErrNotConnected) {
		t.Fatal(err)
	}
	if len(h.evs) != 1 || h.evs[0].History.Reason != ReasonNotConnected {
		t.Fatalf("%+v", h.evs)
	}
	r.err = nil
	s.oldest[chatS] = model.Event{ID: "A", TS: now.Add(-48 * time.Hour)}
	st, err := f.Start(context.Background(), chat, now.Add(-24*time.Hour), "a")
	if err != nil || st != AlreadyStored || len(r.reqs) != 1 {
		t.Fatal(st, err, len(r.reqs))
	}
}
