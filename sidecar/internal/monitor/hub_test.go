package monitor

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/furkanmeclis/pigeonhole/sidecar/internal/model"
)

type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *fakeClock) Add(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

func newHub() (*Hub, *fakeClock) {
	c := &fakeClock{t: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	return New(c.Now), c
}

func ev(id string) model.Event { return model.Event{ID: id, Chat: "c@s.whatsapp.net", Type: "text"} }

func TestHub_WaitReturnsOnPublish(t *testing.T) {
	h, _ := newHub()
	id := h.Open("a1", "p1")
	go func() {
		time.Sleep(30 * time.Millisecond)
		h.Publish(ev("m1"), []string{"p1"})
	}()
	b, err := h.Wait(context.Background(), "a1", id, 2*time.Second)
	if err != nil || len(b.Events) != 1 || b.Events[0].ID != "m1" {
		t.Fatalf("got %+v err=%v", b, err)
	}
}

func TestHub_BufferedReturnedImmediately(t *testing.T) {
	h, _ := newHub()
	id := h.Open("a1", "p1")
	h.Publish(ev("m1"), []string{"p1"})
	h.Publish(ev("m2"), []string{"p1"})
	b, err := h.Wait(context.Background(), "a1", id, time.Second)
	if err != nil || len(b.Events) != 2 || b.Events[0].ID != "m1" || b.Events[1].ID != "m2" {
		t.Fatalf("got %+v err=%v", b, err)
	}
	b, _ = h.Wait(context.Background(), "a1", id, 30*time.Millisecond)
	if len(b.Events) != 0 {
		t.Fatalf("buffer not drained: %+v", b)
	}
}

func TestHub_WaitTimeoutEmpty(t *testing.T) {
	h, _ := newHub()
	id := h.Open("a1", "p1")
	start := time.Now()
	b, err := h.Wait(context.Background(), "a1", id, 50*time.Millisecond)
	if err != nil || len(b.Events) != 0 || b.Dropped != 0 {
		t.Fatalf("got %+v err=%v", b, err)
	}
	if time.Since(start) < 40*time.Millisecond {
		t.Fatal("returned too early")
	}
}

func TestHub_OnlyProjectEvents(t *testing.T) {
	h, _ := newHub()
	id := h.Open("a1", "p1")
	h.Publish(ev("x"), []string{"p2", "p3"})
	h.Publish(ev("y"), nil)
	b, _ := h.Wait(context.Background(), "a1", id, 30*time.Millisecond)
	if len(b.Events) != 0 {
		t.Fatalf("leak: %+v", b)
	}
	h.Publish(ev("z"), []string{"p2", "p1"})
	b, _ = h.Wait(context.Background(), "a1", id, 30*time.Millisecond)
	if len(b.Events) != 1 || b.Events[0].ID != "z" {
		t.Fatalf("got %+v", b)
	}
}

func TestHub_OtherAgentCannotWait(t *testing.T) {
	h, _ := newHub()
	id := h.Open("a1", "p1")
	if _, err := h.Wait(context.Background(), "a2", id, 10*time.Millisecond); !errors.Is(err, ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
	if _, err := h.Wait(context.Background(), "a1", "mon_nope", 10*time.Millisecond); !errors.Is(err, ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
}

func TestHub_IdleSweep10m(t *testing.T) {
	h, c := newHub()
	idle := h.Open("a1", "p1")
	active := h.Open("a1", "p1")
	c.Add(9 * time.Minute)
	if _, err := h.Wait(context.Background(), "a1", active, time.Millisecond); err != nil {
		t.Fatal(err)
	}
	c.Add(time.Minute) // idle at 10m, active at 1m
	h.Sweep()
	if _, err := h.Wait(context.Background(), "a1", idle, time.Millisecond); !errors.Is(err, ErrNotFound) {
		t.Fatalf("idle should be swept, got %v", err)
	}
	if _, err := h.Wait(context.Background(), "a1", active, time.Millisecond); err != nil {
		t.Fatalf("active swept: %v", err)
	}
	if n := len(h.Active()); n != 1 {
		t.Fatalf("active=%d", n)
	}
}

func TestHub_CloseAgentUnblocksWait(t *testing.T) {
	h, _ := newHub()
	id := h.Open("a1", "p1")
	errc := make(chan error, 1)
	go func() {
		_, err := h.Wait(context.Background(), "a1", id, 5*time.Second)
		errc <- err
	}()
	time.Sleep(30 * time.Millisecond)
	h.CloseAgent("a1")
	select {
	case err := <-errc:
		if !errors.Is(err, ErrClosed) {
			t.Fatalf("want ErrClosed got %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("waiter not woken")
	}
	if _, err := h.Wait(context.Background(), "a1", id, time.Millisecond); !errors.Is(err, ErrNotFound) {
		t.Fatalf("after close want ErrNotFound got %v", err)
	}
}

func TestHub_CloseAndCloseProjectUnblock(t *testing.T) {
	h, _ := newHub()
	m1 := h.Open("a1", "p1")
	m2 := h.Open("a2", "p1")
	m3 := h.Open("a3", "p2")
	var wg sync.WaitGroup
	res := make([]error, 2)
	for i, p := range []struct{ a, m string }{{"a1", m1}, {"a2", m2}} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, res[i] = h.Wait(context.Background(), p.a, p.m, 5*time.Second)
		}()
	}
	time.Sleep(30 * time.Millisecond)
	h.CloseProject("p1")
	wg.Wait()
	for _, e := range res {
		if !errors.Is(e, ErrClosed) {
			t.Fatalf("got %v", e)
		}
	}
	if len(h.Active()) != 1 {
		t.Fatal("p2 monitor should remain")
	}
	h.Close(m3)
	if len(h.Active()) != 0 {
		t.Fatal("expected none")
	}
}

func TestHub_MembershipChangeAppliesLive(t *testing.T) {
	h, _ := newHub()
	id := h.Open("a1", "p1")
	h.CloseProject("p1")
	h.Publish(ev("late"), []string{"p1"})
	if _, err := h.Wait(context.Background(), "a1", id, time.Millisecond); !errors.Is(err, ErrNotFound) {
		t.Fatalf("got %v", err)
	}
	id2 := h.Open("a1", "p1") // reopen sees only new events
	b, _ := h.Wait(context.Background(), "a1", id2, 20*time.Millisecond)
	if len(b.Events) != 0 {
		t.Fatalf("got %+v", b)
	}
}

func TestHub_OverflowDropped(t *testing.T) {
	h, _ := newHub()
	id := h.Open("a1", "p1")
	for i := 0; i < 520; i++ {
		h.Publish(ev(fmt.Sprint(i)), []string{"p1"})
	}
	b, err := h.Wait(context.Background(), "a1", id, time.Second)
	if err != nil || len(b.Events) != 500 || b.Dropped != 20 {
		t.Fatalf("len=%d dropped=%d err=%v", len(b.Events), b.Dropped, err)
	}
	if b.Events[0].ID != "20" || b.Events[499].ID != "519" {
		t.Fatalf("oldest not dropped: %s..%s", b.Events[0].ID, b.Events[499].ID)
	}
	b, _ = h.Wait(context.Background(), "a1", id, 20*time.Millisecond)
	if b.Dropped != 0 || len(b.Events) != 0 {
		t.Fatalf("dropped not reset: %+v", b)
	}
}

func TestHub_SecondConcurrentWaitBusy(t *testing.T) {
	h, _ := newHub()
	id := h.Open("a1", "p1")
	done := make(chan struct{})
	go func() {
		h.Wait(context.Background(), "a1", id, 300*time.Millisecond)
		close(done)
	}()
	time.Sleep(50 * time.Millisecond)
	if _, err := h.Wait(context.Background(), "a1", id, 10*time.Millisecond); !errors.Is(err, ErrBusy) {
		t.Fatalf("want ErrBusy got %v", err)
	}
	<-done
	if _, err := h.Wait(context.Background(), "a1", id, 10*time.Millisecond); err != nil {
		t.Fatalf("after first finished: %v", err)
	}
}

func TestHub_TimeoutClamp(t *testing.T) {
	if clampWait(0) != DefaultWait || clampWait(-time.Second) != DefaultWait {
		t.Fatal("non-positive must be default")
	}
	if clampWait(10*time.Minute) != MaxWait {
		t.Fatal("must clamp to max")
	}
	if clampWait(7*time.Second) != 7*time.Second {
		t.Fatal("pass-through")
	}
	if DefaultWait != 25*time.Second || MaxWait != 55*time.Second || IdleTimeout != 10*time.Minute {
		t.Fatal("constants")
	}
}

func TestHub_AgentMonitorCapEvictsLRU(t *testing.T) {
	h, c := newHub()
	var ids []string
	for i := 0; i < MaxPerAgent; i++ {
		ids = append(ids, h.Open("a1", "p1"))
		c.Add(time.Second)
	}
	// touch the first so the second becomes LRU
	if _, err := h.Wait(context.Background(), "a1", ids[0], time.Millisecond); err != nil {
		t.Fatal(err)
	}
	other := h.Open("a2", "p1")
	extra := h.Open("a1", "p1")
	if _, err := h.Wait(context.Background(), "a1", ids[1], time.Millisecond); !errors.Is(err, ErrNotFound) {
		t.Fatalf("LRU not evicted: %v", err)
	}
	for _, id := range append([]string{ids[0], extra}, ids[2:]...) {
		if _, err := h.Wait(context.Background(), "a1", id, time.Millisecond); err != nil {
			t.Fatalf("%s: %v", id, err)
		}
	}
	if _, err := h.Wait(context.Background(), "a2", other, time.Millisecond); err != nil {
		t.Fatal("other agent affected")
	}
	if n := len(h.Active()); n != MaxPerAgent+1 {
		t.Fatalf("active=%d", n)
	}
}

func TestHub_CtxCancel(t *testing.T) {
	h, _ := newHub()
	id := h.Open("a1", "p1")
	ctx, cancel := context.WithCancel(context.Background())
	errc := make(chan error, 1)
	go func() { _, err := h.Wait(ctx, "a1", id, 5*time.Second); errc <- err }()
	time.Sleep(30 * time.Millisecond)
	cancel()
	select {
	case err := <-errc:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("got %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("not woken")
	}
	// monitor still usable and not stuck busy
	if _, err := h.Wait(context.Background(), "a1", id, time.Millisecond); err != nil {
		t.Fatalf("after cancel: %v", err)
	}
}

func TestHub_PublishNeverBlocks(t *testing.T) {
	h, _ := newHub()
	id := h.Open("a1", "p1")
	start := time.Now()
	for i := 0; i < 10000; i++ {
		h.Publish(ev(fmt.Sprint(i)), []string{"p1"})
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("publish too slow: %v", d)
	}
	b, _ := h.Wait(context.Background(), "a1", id, time.Second)
	if len(b.Events) != 500 || b.Dropped != 9500 {
		t.Fatalf("len=%d dropped=%d", len(b.Events), b.Dropped)
	}
}

func TestHub_ActiveInfo(t *testing.T) {
	h, c := newHub()
	a := h.Open("a1", "p1")
	c.Add(time.Second)
	b := h.Open("a2", "p2")
	h.Publish(ev("x"), []string{"p2"})
	got := h.Active()
	if len(got) != 2 || got[0].ID != a || got[1].ID != b || got[1].Buffered != 1 || got[1].AgentID != "a2" || got[1].ProjectID != "p2" {
		t.Fatalf("%+v", got)
	}
}

func TestHub_NoGoroutineLeakOnTimeout(t *testing.T) {
	h, _ := newHub()
	id := h.Open("a1", "p1")
	runtime.GC()
	before := runtime.NumGoroutine()
	for i := 0; i < 20; i++ {
		h.Wait(context.Background(), "a1", id, 5*time.Millisecond)
	}
	time.Sleep(50 * time.Millisecond)
	if after := runtime.NumGoroutine(); after > before {
		t.Fatalf("goroutines %d -> %d", before, after)
	}
}

func TestHub_ExcludeOwn(t *testing.T) {
	h := New(nil)
	all := h.Open("a", "p")
	notOwn := h.OpenWith("a", "p", Options{ExcludeOwn: true})
	h.Publish(model.Event{ID: "own", FromMe: true}, []string{"p"})
	h.Publish(model.Event{ID: "theirs"}, []string{"p"})
	b, err := h.Wait(context.Background(), "a", all, time.Millisecond)
	if err != nil || len(b.Events) != 2 {
		t.Fatalf("all: %+v %v", b, err)
	}
	b, err = h.Wait(context.Background(), "a", notOwn, time.Millisecond)
	if err != nil || len(b.Events) != 1 || b.Events[0].ID != "theirs" {
		t.Fatalf("exclude own: %+v %v", b, err)
	}
}

func TestHub_PrependQueuesBeforeLiveAndDedups(t *testing.T) {
	h := New(nil)
	id := h.OpenWith("a", "p", Options{ExcludeOwn: true})
	h.Publish(model.Event{ID: "L1", Chat: "c", Type: "text"}, []string{"p"})
	h.Publish(model.Event{ID: "R2", Chat: "c", Type: "text"}, []string{"p"}) // also in replay
	q := h.Prepend(id, []model.Event{
		{ID: "R1", Chat: "c", Type: "text"},
		{ID: "own", Chat: "c", Type: "text", FromMe: true},
		{ID: "R2", Chat: "c", Type: "text"},
	})
	if len(q) != 1 || q[0].ID != "R1" {
		t.Fatalf("prepended %+v, want only R1 (own filtered, R2 already queued)", q)
	}
	b, err := h.Wait(context.Background(), "a", id, time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, ev := range b.Events {
		got = append(got, ev.ID)
	}
	if strings.Join(got, ",") != "R1,L1,R2" {
		t.Fatalf("order %v", got)
	}
	if len(h.Prepend("missing", []model.Event{{ID: "x"}})) != 0 {
		t.Fatal("prepend to a missing monitor")
	}
}

func TestHub_Cursor(t *testing.T) {
	h := New(nil)
	id := h.Open("a", "p")
	want := func(w string) {
		t.Helper()
		if c := h.Cursor(id); c != w {
			t.Fatalf("cursor %q, want %q", c, w)
		}
	}
	h.StartCursor(id, "", Position{"E5", 5}) // no replay: the newest stored message
	want("E5")
	h.Advance(id, Position{}) // a batch without stored messages (history_filled)
	want("E5")
	h.Advance(id, Position{"E9", 9})
	want("E9")
	h.Advance(id, Position{"E2", 2}) // an edit of an old message
	want("E9")

	h.StartCursor(id, "E1", Position{"E5", 5}) // a replay is queued
	want("E1")
	h.Advance(id, Position{"E4", 4}) // E5 was filtered out of it
	want("E5")
	if c := h.Cursor("mon_x"); c != "" {
		t.Fatalf("unknown monitor %q", c)
	}
}

func TestHub_ReplayedThenPublishedDeliveredOnce(t *testing.T) {
	h, clk := newHub()
	id := h.Open("a", "p")
	x := model.Event{ID: "X", Chat: "c", Type: "text"}
	h.Prepend(id, []model.Event{x})
	h.Publish(x, []string{"p"}) // saved before the replay read, published after it
	h.Publish(x, []string{"p"}) // a genuine second publish (e.g. re-sent) is delivered
	b, err := h.Wait(context.Background(), "a", id, time.Millisecond)
	if err != nil || len(b.Events) != 2 {
		t.Fatalf("got %+v %v, want X twice (replay + second publish)", b.Events, err)
	}
	// The replayed key expires: after ReplayDedupTTL a publish is delivered again.
	h.Prepend(id, []model.Event{{ID: "Y", Chat: "c", Type: "text"}})
	clk.Add(ReplayDedupTTL + time.Second)
	h.Publish(model.Event{ID: "Y", Chat: "c", Type: "text"}, []string{"p"})
	b, _ = h.Wait(context.Background(), "a", id, time.Millisecond)
	if len(b.Events) != 2 {
		t.Fatalf("after TTL got %d events, want 2", len(b.Events))
	}
}

func TestHub_ReplayDedupBounded(t *testing.T) {
	h, _ := newHub()
	id := h.Open("a", "p")
	var evs []model.Event
	for i := 0; i < ReplayDedupMax+50; i++ {
		evs = append(evs, model.Event{ID: fmt.Sprintf("E%d", i), Chat: "c", Type: "text"})
	}
	h.Prepend(id, evs)
	h.mu.Lock()
	n := len(h.mons[id].replayed)
	h.mu.Unlock()
	if n > ReplayDedupMax {
		t.Fatalf("replayed set has %d keys, max %d", n, ReplayDedupMax)
	}
}

func TestHub_ReplayCapLeavesRoomForLive(t *testing.T) {
	if ReplayCap >= BufferSize {
		t.Fatalf("ReplayCap %d must leave room below BufferSize %d", ReplayCap, BufferSize)
	}
	h := New(nil)
	id := h.Open("a", "p")
	var evs []model.Event
	for i := 0; i < ReplayCap; i++ {
		evs = append(evs, model.Event{ID: fmt.Sprintf("R%d", i), Chat: "c", Type: "text"})
	}
	h.Prepend(id, evs)
	for i := 0; i < BufferSize-ReplayCap-1; i++ {
		h.Publish(model.Event{ID: fmt.Sprintf("L%d", i), Chat: "c", Type: "text"}, []string{"p"})
	}
	b, _ := h.Wait(context.Background(), "a", id, time.Millisecond)
	if b.Dropped != 0 || b.Events[0].ID != "R0" {
		t.Fatalf("dropped %d, first %s", b.Dropped, b.Events[0].ID)
	}
}

func TestHub_AlertsOnly(t *testing.T) {
	h, _ := newHub()
	id := h.OpenWith("a", "p", Options{AlertsOnly: true})
	all := h.Open("a", "p")
	h.Publish(model.Event{ID: "1", Chat: "c", Type: "text"}, []string{"p"})
	h.Publish(model.Event{ID: "2", Chat: "c", Type: "text", Alert: &model.Alert{Keywords: []string{"acil"}}}, []string{"p"})
	h.Publish(model.Event{Chat: "c", Type: "history_filled", History: &model.HistoryFill{Count: 3}}, []string{"p"})
	got := h.Prepend(id, []model.Event{{ID: "0", Chat: "c", Type: "text"}, {ID: "00", Chat: "c", Type: "text", Alert: &model.Alert{}}})
	if len(got) != 1 || got[0].ID != "00" {
		t.Fatalf("prepend %+v", got)
	}
	b, err := h.Wait(context.Background(), "a", id, time.Millisecond)
	if err != nil || len(b.Events) != 3 || b.Events[0].ID != "00" || b.Events[1].ID != "2" || b.Events[2].Type != "history_filled" {
		t.Fatalf("%+v %v", b.Events, err)
	}
	if b, _ := h.Wait(context.Background(), "a", all, time.Millisecond); len(b.Events) != 3 {
		t.Fatalf("plain monitor gets everything: %d", len(b.Events))
	}
}

func TestHub_CloseAgentExcept(t *testing.T) {
	h, _ := newHub()
	lost := h.Open("a1", "p1")
	kept := h.Open("a1", "p2")
	other := h.Open("a2", "p1")
	errc := make(chan error, 1)
	go func() {
		_, err := h.Wait(context.Background(), "a1", lost, 5*time.Second)
		errc <- err
	}()
	time.Sleep(30 * time.Millisecond)
	h.CloseAgentExcept("a1", []string{"p2", "p3"})
	select {
	case err := <-errc:
		if !errors.Is(err, ErrClosed) {
			t.Fatalf("want ErrClosed got %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("waiter not woken")
	}
	ids := map[string]bool{}
	for _, m := range h.Active() {
		ids[m.ID] = true
	}
	if ids[lost] || !ids[kept] || !ids[other] {
		t.Fatalf("active %v", ids)
	}
	// Events of the lost project no longer reach the agent.
	h.Publish(model.Event{ID: "x", Chat: "c"}, []string{"p1"})
	if b, err := h.Wait(context.Background(), "a1", kept, time.Millisecond); err != nil || len(b.Events) != 0 {
		t.Fatalf("kept monitor got %+v %v", b, err)
	}
}

func TestHub_ClosedRemembersAccessRemoval(t *testing.T) {
	h, c := newHub()
	lost := h.Open("a1", "p1")
	kept := h.Open("a1", "p2")
	other := h.Open("a2", "p1")
	idle := h.Open("a1", "p2")
	h.CloseAgentExcept("a1", []string{"p2"})
	if ts, ok := h.Closed("a1", lost); !ok || ts.Reason != ReasonAccessRemoved || ts.ProjectID != "p1" {
		t.Fatalf("lost monitor: %+v %v", ts, ok)
	}
	if _, ok := h.Closed("a2", lost); ok {
		t.Fatal("another agent sees the tombstone")
	}
	if _, ok := h.Closed("a1", kept); ok {
		t.Fatal("open monitor reported closed")
	}
	if _, ok := h.Closed("a2", other); ok {
		t.Fatal("other agent's monitor closed")
	}
	// Generic closes (idle expiry) record no reason.
	c.Add(IdleTimeout)
	h.Sweep()
	if _, ok := h.Closed("a1", idle); ok {
		t.Fatal("idle sweep recorded a reason")
	}
	c.Add(ClosedTTL)
	h.Sweep()
	if _, ok := h.Closed("a1", lost); ok {
		t.Fatal("tombstone outlived ClosedTTL")
	}
}
