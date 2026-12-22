// Package limits enforces mandatory send rate limits (sliding windows) and a
// global kill switch. Limits can be tuned but never disabled.
package limits

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"sync"
	"time"
)

const (
	minuteWindow = time.Minute
	hourWindow   = time.Hour
	dayWindow    = 24 * time.Hour
)

// Config holds per-window caps. Values <= 0 fall back to defaults.
type Config struct {
	AgentPerMin   int
	AgentPerHour  int
	ChatPerHour   int
	AccountPerDay int
}

// DefaultConfig returns the default caps: 6/min, 60/h per agent, 20/h per chat, 200/day account.
func DefaultConfig() Config {
	return Config{AgentPerMin: 6, AgentPerHour: 60, ChatPerHour: 20, AccountPerDay: 200}
}

func (c Config) normalized() Config {
	d := DefaultConfig()
	if c.AgentPerMin <= 0 {
		c.AgentPerMin = d.AgentPerMin
	}
	if c.AgentPerHour <= 0 {
		c.AgentPerHour = d.AgentPerHour
	}
	if c.ChatPerHour <= 0 {
		c.ChatPerHour = d.ChatPerHour
	}
	if c.AccountPerDay <= 0 {
		c.AccountPerDay = d.AccountPerDay
	}
	return c
}

// ErrKillSwitch is returned while the global kill switch is on.
var ErrKillSwitch = errors.New("kill switch active")

// ErrRateLimited is returned when a window cap is hit.
type ErrRateLimited struct {
	Scope      string // agent_minute | agent_hour | chat_hour | account_day
	RetryAfter time.Duration
}

func (e *ErrRateLimited) Error() string {
	return fmt.Sprintf("rate limited (%s), retry after %s", e.Scope, e.RetryAfter.Round(time.Second))
}

// Limiter is safe for concurrent use.
type Limiter struct {
	mu    sync.Mutex
	cfg   Config
	clock func() time.Time
	kill  bool
	// blockReads: while the kill switch is on, agents may not read either.
	blockReads bool
	agents     map[string][]time.Time // sends within last hour, ascending
	chats      map[string][]time.Time // sends within last hour, ascending
	day        []time.Time            // account sends within last 24h, ascending
	rnd        func(n int64) int64    // uniform in [0,n); injectable for tests
}

// New builds a Limiter. nil clock means time.Now.
func New(cfg Config, clock func() time.Time) *Limiter {
	if clock == nil {
		clock = time.Now
	}
	return &Limiter{
		cfg:    cfg.normalized(),
		clock:  clock,
		agents: map[string][]time.Time{},
		chats:  map[string][]time.Time{},
		rnd:    rand.Int64N,
	}
}

// SetConfig updates caps live. Values <= 0 use defaults.
func (l *Limiter) SetConfig(cfg Config) {
	l.mu.Lock()
	l.cfg = cfg.normalized()
	l.mu.Unlock()
}

func (l *Limiter) SetKill(on bool) {
	l.mu.Lock()
	l.kill = on
	l.mu.Unlock()
}

func (l *Limiter) Killed() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.kill
}

// SetBlockReads sets the owner's "kill switch also blocks reading" preference. It has no
// effect while the kill switch is off.
func (l *Limiter) SetBlockReads(on bool) {
	l.mu.Lock()
	l.blockReads = on
	l.mu.Unlock()
}

// ReadsBlocked reports whether agents may not read: the kill switch is on and the owner
// chose that it also blocks reading.
func (l *Limiter) ReadsBlocked() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.kill && l.blockReads
}

// prune drops entries at or past the window edge. ts is ascending.
func prune(ts []time.Time, now time.Time, window time.Duration) []time.Time {
	i := 0
	for i < len(ts) && now.Sub(ts[i]) >= window {
		i++
	}
	if i == 0 {
		return ts
	}
	if i == len(ts) {
		return nil
	}
	return append(ts[:0:0], ts[i:]...)
}

// inWindow returns the entries younger than window (ts ascending).
func inWindow(ts []time.Time, now time.Time, window time.Duration) []time.Time {
	i := 0
	for i < len(ts) && now.Sub(ts[i]) >= window {
		i++
	}
	return ts[i:]
}

func limited(scope string, oldest, now time.Time, window time.Duration) error {
	return &ErrRateLimited{Scope: scope, RetryAfter: oldest.Add(window).Sub(now)}
}

// Allow checks kill switch, agent/min, agent/hour, chat/hour, account/day in
// that order. If all pass the send is recorded in every window; otherwise
// nothing is recorded.
func (l *Limiter) Allow(agentID, chat string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.kill {
		return ErrKillSwitch
	}
	now := l.clock()

	at := l.pruneKey(l.agents, agentID, now, hourWindow)
	ct := l.pruneKey(l.chats, chat, now, hourWindow)
	l.day = prune(l.day, now, dayWindow)

	if m := inWindow(at, now, minuteWindow); len(m) >= l.cfg.AgentPerMin {
		return limited("agent_minute", m[len(m)-l.cfg.AgentPerMin], now, minuteWindow)
	}
	if len(at) >= l.cfg.AgentPerHour {
		return limited("agent_hour", at[len(at)-l.cfg.AgentPerHour], now, hourWindow)
	}
	if len(ct) >= l.cfg.ChatPerHour {
		return limited("chat_hour", ct[len(ct)-l.cfg.ChatPerHour], now, hourWindow)
	}
	if len(l.day) >= l.cfg.AccountPerDay {
		return limited("account_day", l.day[len(l.day)-l.cfg.AccountPerDay], now, dayWindow)
	}

	l.agents[agentID] = append(at, now)
	l.chats[chat] = append(ct, now)
	l.day = append(l.day, now)
	return nil
}

// pruneKey prunes one key's window and deletes the key if empty.
func (l *Limiter) pruneKey(m map[string][]time.Time, key string, now time.Time, window time.Duration) []time.Time {
	ts := prune(m[key], now, window)
	if len(ts) == 0 {
		delete(m, key)
		return nil
	}
	m[key] = ts
	return ts
}

// Gc drops expired entries and empty keys.
func (l *Limiter) Gc() {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.clock()
	for k := range l.agents {
		l.pruneKey(l.agents, k, now, hourWindow)
	}
	for k := range l.chats {
		l.pruneKey(l.chats, k, now, hourWindow)
	}
	l.day = prune(l.day, now, dayWindow)
}

// Snapshot returns the account/day window timestamps for persistence.
func (l *Limiter) Snapshot() []time.Time {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.day = prune(l.day, l.clock(), dayWindow)
	return append([]time.Time(nil), l.day...)
}

// Restore reloads account/day timestamps, dropping those older than 24h.
func (l *Limiter) Restore(ts []time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.clock()
	cp := append([]time.Time(nil), ts...)
	// sort ascending (insertion sort; input is normally already sorted)
	for i := 1; i < len(cp); i++ {
		for j := i; j > 0 && cp[j].Before(cp[j-1]); j-- {
			cp[j], cp[j-1] = cp[j-1], cp[j]
		}
	}
	l.day = prune(cp, now, dayWindow)
}

// Jitter returns a uniform random delay in [1s, 3s] to wait between sends.
func (l *Limiter) Jitter() time.Duration {
	return time.Second + time.Duration(l.rnd(int64(2*time.Second)+1))
}

// Window is one cap's current fill. Key names the busiest agent or chat for the per-agent and
// per-chat windows (empty when nothing was sent).
type Window struct {
	Used  int    `json:"used"`
	Limit int    `json:"limit"`
	Key   string `json:"key,omitempty"`
}

// Usage is how full each window is right now. The per-agent and per-chat windows report the
// busiest agent or chat, since that is the one closest to its cap.
type Usage struct {
	AccountDay  Window `json:"account_day"`
	ChatHour    Window `json:"chat_hour"`
	AgentMinute Window `json:"agent_minute"`
	AgentHour   Window `json:"agent_hour"`
	Kill        bool   `json:"kill"`
}

// busiest returns the key with the most entries in window (ties: smallest key, for stable
// output) and that count.
func busiest(m map[string][]time.Time, now time.Time, window time.Duration) (string, int) {
	key, n := "", 0
	for k, ts := range m {
		c := len(inWindow(ts, now, window))
		if c > n || (c == n && c > 0 && k < key) {
			key, n = k, c
		}
	}
	return key, n
}

// Usage reports the current fill of every window. It does not modify the limiter.
func (l *Limiter) Usage() Usage {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.clock()
	u := Usage{
		AccountDay:  Window{Used: len(inWindow(l.day, now, dayWindow)), Limit: l.cfg.AccountPerDay},
		ChatHour:    Window{Limit: l.cfg.ChatPerHour},
		AgentMinute: Window{Limit: l.cfg.AgentPerMin},
		AgentHour:   Window{Limit: l.cfg.AgentPerHour},
		Kill:        l.kill,
	}
	u.ChatHour.Key, u.ChatHour.Used = busiest(l.chats, now, hourWindow)
	u.AgentMinute.Key, u.AgentMinute.Used = busiest(l.agents, now, minuteWindow)
	u.AgentHour.Key, u.AgentHour.Used = busiest(l.agents, now, hourWindow)
	return u
}
