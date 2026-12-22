package limits

import (
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

func newTest() (*Limiter, *fakeClock) {
	c := &fakeClock{t: time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)}
	return New(DefaultConfig(), c.Now), c
}

func scopeOf(t *testing.T, err error) *ErrRateLimited {
	t.Helper()
	var rl *ErrRateLimited
	if !errors.As(err, &rl) {
		t.Fatalf("want *ErrRateLimited, got %v", err)
	}
	return rl
}

func TestLimiter_AgentPerMinute6(t *testing.T) {
	l, _ := newTest()
	for i := 0; i < 6; i++ {
		if err := l.Allow("a", fmt.Sprintf("chat%d", i)); err != nil {
			t.Fatalf("send %d: %v", i, err)
		}
	}
	rl := scopeOf(t, l.Allow("a", "chatX"))
	if rl.Scope != "agent_minute" {
		t.Fatalf("scope=%s", rl.Scope)
	}
	// other agent unaffected
	if err := l.Allow("b", "chatX"); err != nil {
		t.Fatal(err)
	}
}

func TestLimiter_AgentPerHour60(t *testing.T) {
	l, c := newTest()
	for i := 0; i < 60; i++ {
		if err := l.Allow("a", fmt.Sprintf("chat%d", i)); err != nil {
			t.Fatalf("send %d: %v", i, err)
		}
		c.Advance(11 * time.Second) // 5.45/min, under minute cap; 60 sends in 660s
	}
	rl := scopeOf(t, l.Allow("a", "chatX"))
	if rl.Scope != "agent_hour" {
		t.Fatalf("scope=%s", rl.Scope)
	}
}

func TestLimiter_ChatPerHour20(t *testing.T) {
	l, c := newTest()
	for i := 0; i < 20; i++ {
		// rotate agents to avoid agent caps
		if err := l.Allow(fmt.Sprintf("agent%d", i), "chat1"); err != nil {
			t.Fatalf("send %d: %v", i, err)
		}
		c.Advance(time.Second)
	}
	rl := scopeOf(t, l.Allow("agentZ", "chat1"))
	if rl.Scope != "chat_hour" {
		t.Fatalf("scope=%s", rl.Scope)
	}
	if err := l.Allow("agentZ", "chat2"); err != nil {
		t.Fatal(err)
	}
}

func TestLimiter_AccountPerDay200(t *testing.T) {
	l, c := newTest()
	for i := 0; i < 200; i++ {
		if err := l.Allow(fmt.Sprintf("agent%d", i), fmt.Sprintf("chat%d", i)); err != nil {
			t.Fatalf("send %d: %v", i, err)
		}
		c.Advance(time.Second)
	}
	rl := scopeOf(t, l.Allow("new", "newchat"))
	if rl.Scope != "account_day" {
		t.Fatalf("scope=%s", rl.Scope)
	}
}

func TestLimiter_KillSwitch(t *testing.T) {
	l, _ := newTest()
	if l.Killed() {
		t.Fatal("killed by default")
	}
	l.SetKill(true)
	if !l.Killed() {
		t.Fatal("not killed")
	}
	if err := l.Allow("a", "c"); !errors.Is(err, ErrKillSwitch) {
		t.Fatalf("got %v", err)
	}
	l.SetKill(false)
	if err := l.Allow("a", "c"); err != nil {
		t.Fatal(err)
	}
}

func TestLimiter_SlidingWindowRecovers(t *testing.T) {
	l, c := newTest()
	for i := 0; i < 6; i++ {
		_ = l.Allow("a", fmt.Sprintf("c%d", i))
	}
	if err := l.Allow("a", "x"); err == nil {
		t.Fatal("expected limit")
	}
	c.Advance(59 * time.Second)
	if err := l.Allow("a", "x"); err == nil {
		t.Fatal("still limited at 59s")
	}
	c.Advance(2 * time.Second)
	if err := l.Allow("a", "x"); err != nil {
		t.Fatalf("should recover: %v", err)
	}
}

func TestLimiter_DeniedDoesNotConsume(t *testing.T) {
	l, c := newTest()
	// fill chat1 hour cap using many agents
	for i := 0; i < 20; i++ {
		if err := l.Allow(fmt.Sprintf("ag%d", i), "chat1"); err != nil {
			t.Fatal(err)
		}
	}
	// denied sends from agent "a" on chat1 must not consume a's agent or account budget
	for i := 0; i < 50; i++ {
		scopeOf(t, l.Allow("a", "chat1"))
	}
	c.Advance(0)
	for i := 0; i < 6; i++ {
		if err := l.Allow("a", fmt.Sprintf("other%d", i)); err != nil {
			t.Fatalf("a send %d should pass: %v", i, err)
		}
	}
	if got := len(l.Snapshot()); got != 26 {
		t.Fatalf("account window=%d want 26", got)
	}
}

func TestLimiter_ConfigZeroUsesDefault(t *testing.T) {
	c := &fakeClock{t: time.Unix(1000000, 0)}
	l := New(Config{}, c.Now)
	for i := 0; i < 6; i++ {
		if err := l.Allow("a", "c"+fmt.Sprint(i)); err != nil {
			t.Fatal(err)
		}
	}
	scopeOf(t, l.Allow("a", "z"))

	l.SetConfig(Config{AgentPerMin: 2, AgentPerHour: -5})
	d := DefaultConfig()
	// AgentPerHour -5 -> default; AgentPerMin 2 now < 6 already used
	rl := scopeOf(t, l.Allow("a", "z"))
	if rl.Scope != "agent_minute" {
		t.Fatalf("scope=%s", rl.Scope)
	}
	if d.AgentPerHour != 60 || d.ChatPerHour != 20 || d.AccountPerDay != 200 || d.AgentPerMin != 6 {
		t.Fatalf("defaults wrong: %+v", d)
	}
}

func TestLimiter_RetryAfter(t *testing.T) {
	l, c := newTest()
	for i := 0; i < 6; i++ {
		_ = l.Allow("a", fmt.Sprintf("c%d", i))
		c.Advance(5 * time.Second)
	}
	// oldest at t0, now t0+30s -> retry in 30s
	rl := scopeOf(t, l.Allow("a", "x"))
	if rl.RetryAfter != 30*time.Second {
		t.Fatalf("retry=%v", rl.RetryAfter)
	}
	want := "rate limited (agent_minute), retry after 30s"
	if rl.Error() != want {
		t.Fatalf("msg=%q", rl.Error())
	}
}

func TestLimiter_SnapshotRestore(t *testing.T) {
	l, c := newTest()
	for i := 0; i < 5; i++ {
		_ = l.Allow(fmt.Sprintf("a%d", i), fmt.Sprintf("c%d", i))
		c.Advance(time.Hour)
	}
	snap := l.Snapshot()
	if len(snap) != 5 {
		t.Fatalf("snap=%d", len(snap))
	}
	// new limiter 20h after last send: sends at -4h..-0 relative... restore drops >24h old
	c2 := &fakeClock{t: c.Now().Add(20 * time.Hour)}
	l2 := New(DefaultConfig(), c2.Now)
	l2.Restore(snap)
	// ages: sends were at 0,1,2,3,4h; now = 5h+20h = 25h after first -> ages 25,24,23,22,21h
	// older-than-24h dropped: 25h and 24h(exactly, window is >24h kept? exclusive) -> keep 3
	if got := len(l2.Snapshot()); got != 3 {
		t.Fatalf("restored=%d want 3", got)
	}
}

func TestLimiter_JitterRange(t *testing.T) {
	l, _ := newTest()
	for i := 0; i < 1000; i++ {
		d := l.Jitter()
		if d < time.Second || d > 3*time.Second {
			t.Fatalf("jitter %v out of range", d)
		}
	}
}

func TestLimiter_JitterInjectable(t *testing.T) {
	l, _ := newTest()
	l.rnd = func(n int64) int64 { return 0 }
	if d := l.Jitter(); d != time.Second {
		t.Fatalf("%v", d)
	}
	l.rnd = func(n int64) int64 { return n - 1 }
	if d := l.Jitter(); d != 3*time.Second {
		t.Fatalf("%v", d)
	}
}

func TestLimiter_GcPrunesKeys(t *testing.T) {
	l, c := newTest()
	_ = l.Allow("a", "c")
	c.Advance(25 * time.Hour)
	l.Gc()
	l.mu.Lock()
	n := len(l.agents) + len(l.chats)
	l.mu.Unlock()
	if n != 0 {
		t.Fatalf("keys left=%d", n)
	}
}

func TestLimiter_ConcurrentAllowNeverExceeds(t *testing.T) {
	l, _ := newTest()
	var ok int32
	var wg sync.WaitGroup
	for i := 0; i < 100; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if l.Allow("a", fmt.Sprintf("c%d", i)) == nil {
				atomic.AddInt32(&ok, 1)
			}
		}(i)
	}
	wg.Wait()
	if ok != 6 {
		t.Fatalf("allowed=%d want 6", ok)
	}
}

func TestUsage(t *testing.T) {
	l, c := newTest()
	u := l.Usage()
	if u.AccountDay != (Window{Used: 0, Limit: 200}) || u.ChatHour != (Window{Limit: 20}) ||
		u.AgentMinute != (Window{Limit: 6}) || u.AgentHour != (Window{Limit: 60}) {
		t.Fatalf("empty usage: %+v", u)
	}
	for i := 0; i < 3; i++ {
		if err := l.Allow("a1", "chat1"); err != nil {
			t.Fatal(err)
		}
	}
	if err := l.Allow("a2", "chat2"); err != nil {
		t.Fatal(err)
	}
	u = l.Usage()
	if u.AccountDay.Used != 4 || u.ChatHour != (Window{Used: 3, Limit: 20, Key: "chat1"}) ||
		u.AgentMinute != (Window{Used: 3, Limit: 6, Key: "a1"}) || u.AgentHour != (Window{Used: 3, Limit: 60, Key: "a1"}) {
		t.Fatalf("usage: %+v", u)
	}

	// The minute window empties first; the hour and day windows keep counting.
	c.Advance(2 * time.Minute)
	if err := l.Allow("a2", "chat2"); err != nil {
		t.Fatal(err)
	}
	u = l.Usage()
	if u.AgentMinute != (Window{Used: 1, Limit: 6, Key: "a2"}) || u.AgentHour.Used != 3 || u.AccountDay.Used != 5 {
		t.Fatalf("after 2m: %+v", u)
	}
	c.Advance(time.Hour)
	u = l.Usage()
	if u.AgentHour.Used != 0 || u.ChatHour.Used != 0 || u.AccountDay.Used != 5 {
		t.Fatalf("after 1h: %+v", u)
	}

	l.SetConfig(Config{AgentPerMin: 2, AgentPerHour: 10, ChatPerHour: 5, AccountPerDay: 50})
	l.SetKill(true)
	u = l.Usage()
	if u.AgentMinute.Limit != 2 || u.AccountDay.Limit != 50 || !u.Kill {
		t.Fatalf("config/kill: %+v", u)
	}
}

func TestUsageDoesNotMutate(t *testing.T) {
	l, c := newTest()
	if err := l.Allow("a1", "chat1"); err != nil {
		t.Fatal(err)
	}
	c.Advance(2 * time.Hour)
	_ = l.Usage()
	l.mu.Lock()
	n := len(l.agents["a1"])
	l.mu.Unlock()
	if n != 1 {
		t.Fatalf("Usage pruned the window: %d", n)
	}
}

func TestReadsBlockedNeedsKillAndSetting(t *testing.T) {
	l := New(DefaultConfig(), nil)
	for _, c := range []struct{ kill, block, want bool }{
		{false, false, false}, {true, false, false}, {false, true, false}, {true, true, true},
	} {
		l.SetKill(c.kill)
		l.SetBlockReads(c.block)
		if got := l.ReadsBlocked(); got != c.want {
			t.Errorf("kill=%v block=%v: %v", c.kill, c.block, got)
		}
	}
}
