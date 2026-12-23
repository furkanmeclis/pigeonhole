// Package quiet is quiet hours, a core setting: a weekly schedule of hours in which agents may
// send (mode "allow") or may not send (mode "block"). Times are in the local time zone of the
// computer Pigeonhole runs on. Outside the allowed hours the send tools are refused with the
// time sending reopens, or (owner option) queued and sent once it reopens.
package quiet

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"
)

// Modes.
const (
	ModeAllow = "allow" // agents may send only inside the ranges
	ModeBlock = "block" // agents may not send inside the ranges
)

// MaxRanges is the most ranges per weekday.
const MaxRanges = 6

// SettingKey is where the configuration is stored (JSON).
const SettingKey = "quiet_hours"

// DayNames are the weekdays in configuration order (Monday first).
var DayNames = [7]string{"Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday", "Sunday"}

// Settings is the key/value store the configuration lives in (*store.DB).
type Settings interface {
	GetSetting(ctx context.Context, key string) (string, bool, error)
	SetSetting(ctx context.Context, key, value string) error
}

// Range is one span of a day, "HH:MM" to "HH:MM". A range whose end is not after its start
// runs past midnight into the next day ("22:00"–"07:00"; "20:00"–"00:00" ends at midnight).
type Range struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// Config is the quiet hours configuration.
type Config struct {
	Enabled bool   `json:"enabled"` // default false
	Mode    string `json:"mode"`    // allow | block; default allow
	// Queue: while sending is closed, sends are queued and sent when it opens (default false:
	// they are refused).
	Queue bool `json:"queue"`
	// Days are the ranges per weekday, Monday first.
	Days [7][]Range `json:"days"`

	broken bool // stored configuration unreadable: always closed
}

// Default is the configuration of a fresh install: off.
func Default() Config {
	c := Config{Mode: ModeAllow}
	c.normalize()
	return c
}

func (c *Config) normalize() {
	for i := range c.Days {
		if c.Days[i] == nil {
			c.Days[i] = []Range{}
		}
	}
}

// Broken reports whether the stored configuration could not be read (sending is then closed).
func (c Config) Broken() bool { return c.broken }

// Load reads the stored configuration. Missing means Default() (off). Unreadable, corrupt or
// invalid closes sending with no reopening time (fail closed): the owner sees it in Settings.
func Load(ctx context.Context, s Settings) Config {
	v, ok, err := s.GetSetting(ctx, SettingKey)
	if err == nil && !ok {
		return Default()
	}
	c := Default()
	if err != nil || json.Unmarshal([]byte(v), &c) != nil || c.Validate() != nil {
		b := Default()
		b.Enabled, b.broken = true, true
		return b
	}
	c.normalize()
	return c
}

// Save validates c and stores it.
func Save(ctx context.Context, s Settings, c Config) error {
	if err := c.Validate(); err != nil {
		return err
	}
	c.normalize()
	b, err := json.Marshal(c)
	if err != nil {
		return err
	}
	return s.SetSetting(ctx, SettingKey, string(b))
}

// parseHM parses a strict "HH:MM" (00:00–23:59) into minutes after midnight.
func parseHM(s string) (int, bool) {
	if len(s) != 5 || s[2] != ':' {
		return 0, false
	}
	d := func(b byte) (int, bool) { return int(b - '0'), b >= '0' && b <= '9' }
	h1, ok1 := d(s[0])
	h2, ok2 := d(s[1])
	m1, ok3 := d(s[3])
	m2, ok4 := d(s[4])
	if !ok1 || !ok2 || !ok3 || !ok4 {
		return 0, false
	}
	h, m := h1*10+h2, m1*10+m2
	if h > 23 || m > 59 {
		return 0, false
	}
	return h*60 + m, true
}

// span is a range as minutes of the week: [start, end), Monday 00:00 = 0. end may pass the
// end of the week (a Sunday range past midnight).
type span struct {
	start, end, day int
}

const week = 7 * 24 * 60

// Validate returns the first problem as "field: reason".
func (c Config) Validate() error {
	if c.Mode != ModeAllow && c.Mode != ModeBlock {
		return errors.New(`mode: must be "allow" or "block"`)
	}
	var spans []span
	n := 0
	for d, rs := range c.Days {
		if len(rs) > MaxRanges {
			return fmt.Errorf("days: at most %d ranges on %s", MaxRanges, DayNames[d])
		}
		for _, r := range rs {
			from, ok1 := parseHM(r.From)
			to, ok2 := parseHM(r.To)
			if !ok1 || !ok2 {
				return fmt.Errorf("days: %s: time must be HH:MM (00:00-23:59)", DayNames[d])
			}
			if from == to {
				return fmt.Errorf("days: %s: range %s-%s is empty", DayNames[d], r.From, r.To)
			}
			end := to
			if to < from {
				end += 24 * 60
			}
			base := d * 24 * 60
			spans = append(spans, span{base + from, base + end, d})
			n++
		}
	}
	// Ranges past the end of the week wrap to Monday.
	for _, s := range spans {
		if s.end > week {
			spans = append(spans, span{s.start - week, s.end - week, s.day})
		}
	}
	sort.Slice(spans, func(i, j int) bool { return spans[i].start < spans[j].start })
	for i := 1; i < len(spans); i++ {
		if spans[i].start < spans[i-1].end {
			return fmt.Errorf("days: ranges overlap on %s", DayNames[spans[i].day])
		}
	}
	if c.Enabled && c.Mode == ModeAllow && n == 0 {
		return errors.New("days: add at least one range, or agents could never send")
	}
	return nil
}

// weekday returns t's weekday index, Monday = 0.
func weekday(t time.Time) int { return (int(t.Weekday()) + 6) % 7 }

// bounds returns the start and end of each range that starts on the day of t shifted by
// offset days, in t's location (so daylight saving changes are handled by time.Date).
func (c Config) bounds(t time.Time, offset int) [][2]time.Time {
	y, m, d := t.Date()
	day := time.Date(y, m, d+offset, 12, 0, 0, 0, t.Location())
	var out [][2]time.Time
	for _, r := range c.Days[weekday(day)] {
		from, _ := parseHM(r.From)
		to, _ := parseHM(r.To)
		dd := d + offset
		start := time.Date(y, m, dd, from/60, from%60, 0, 0, t.Location())
		if to <= from {
			dd++
		}
		end := time.Date(y, m, dd, to/60, to%60, 0, 0, t.Location())
		out = append(out, [2]time.Time{start, end})
	}
	return out
}

// inside reports whether t falls in one of the ranges.
func (c Config) inside(t time.Time) bool {
	for _, off := range []int{0, -1} {
		for _, b := range c.bounds(t, off) {
			if !t.Before(b[0]) && t.Before(b[1]) {
				return true
			}
		}
	}
	return false
}

// Open reports whether agents may send at t.
func (c Config) Open(t time.Time) bool {
	switch {
	case !c.Enabled:
		return true
	case c.broken:
		return false
	case c.Mode == ModeBlock:
		return !c.inside(t)
	default:
		return c.inside(t)
	}
}

// NextChange returns the next time after t at which Open changes; ok=false if it never does
// (off, broken, or no ranges that make a difference).
func (c Config) NextChange(t time.Time) (time.Time, bool) {
	if !c.Enabled || c.broken {
		return time.Time{}, false
	}
	var cands []time.Time
	for off := -1; off <= 8; off++ {
		for _, b := range c.bounds(t, off) {
			for _, x := range b {
				if x.After(t) {
					cands = append(cands, x)
				}
			}
		}
	}
	sort.Slice(cands, func(i, j int) bool { return cands[i].Before(cands[j]) })
	now := c.Open(t)
	for _, x := range cands {
		if c.Open(x) != now {
			return x, true
		}
	}
	return time.Time{}, false
}

// State is quiet hours at one moment: for hello, the control API and the tray.
type State struct {
	Enabled bool   `json:"enabled"`
	Mode    string `json:"mode"`
	Queue   bool   `json:"queue"`
	// Open: agents may send now.
	Open bool `json:"open"`
	// Until is when Open next changes (null if never).
	Until *time.Time `json:"until"`
	// Broken: the stored setting could not be read; sending stays closed.
	Broken bool `json:"broken,omitempty"`
}

// StateAt returns the state at t.
func (c Config) StateAt(t time.Time) State {
	st := State{Enabled: c.Enabled, Mode: c.Mode, Queue: c.Queue, Open: c.Open(t), Broken: c.broken}
	if next, ok := c.NextChange(t); ok {
		st.Until = &next
	}
	return st
}

// ClosedMessage is the error an agent gets for a send refused by quiet hours. It names the
// reopening time in the owner's zone (and as RFC 3339) and tells the agent not to retry before
// then: a retry loop only fills the audit log.
func ClosedMessage(st State) string {
	if st.Until == nil {
		return "Sending is paused by quiet hours and no reopening time is set. Do not retry; the owner has to change the quiet hours first."
	}
	u := *st.Until
	return fmt.Sprintf("Sending is paused by quiet hours until %s (%s) on %s %s (%s). Do not retry before then.",
		u.Format("15:04"), ZoneName(u), u.Weekday().String()[:3], u.Format("2006-01-02"), u.Format(time.RFC3339))
}

// ZoneName is the IANA name of t's zone (e.g. Europe/Istanbul) when it is known, else its
// abbreviation or UTC offset. time.Local is named "Local"; its real name comes from TZ or the
// /etc/localtime link (macOS, Linux). Windows has neither, so there it is the abbreviation.
func ZoneName(t time.Time) string {
	if n := t.Location().String(); n != "Local" && n != "" {
		return n
	}
	if n := localZoneName(); n != "" {
		return n
	}
	return t.Format("MST")
}

func localZoneName() string {
	if tz := strings.TrimPrefix(os.Getenv("TZ"), ":"); tz != "" && !strings.HasPrefix(tz, "/") {
		return tz
	}
	link, err := os.Readlink("/etc/localtime")
	if err != nil {
		return ""
	}
	if i := strings.LastIndex(link, "zoneinfo/"); i >= 0 {
		return link[i+len("zoneinfo/"):]
	}
	return ""
}
