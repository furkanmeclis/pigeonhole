package quiet

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

var ist = time.FixedZone("UTC+3", 3*3600)

// 2026-12-28 is a Monday.
func at(day, h, m int) time.Time { return time.Date(2026, 12, 28+day, h, m, 0, 0, ist) }

func cfg(mode string, days map[int][]Range) Config {
	c := Default()
	c.Enabled, c.Mode = true, mode
	for d, rs := range days {
		c.Days[d] = rs
	}
	return c
}

func weekdays(from, to string) map[int][]Range {
	m := map[int][]Range{}
	for d := 0; d < 5; d++ {
		m[d] = []Range{{from, to}}
	}
	return m
}

func TestDefaultIsOffAndOpen(t *testing.T) {
	c := Default()
	if c.Enabled || !c.Open(at(0, 3, 0)) {
		t.Fatal("default must be off and open")
	}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestAllowMode(t *testing.T) {
	c := cfg(ModeAllow, weekdays("09:00", "18:00"))
	for _, tc := range []struct {
		t    time.Time
		open bool
	}{
		{at(0, 8, 59), false}, {at(0, 9, 0), true}, {at(0, 17, 59), true}, {at(0, 18, 0), false},
		{at(5, 12, 0), false}, // Saturday
		{at(4, 12, 0), true},  // Friday
	} {
		if got := c.Open(tc.t); got != tc.open {
			t.Errorf("%v: open=%v want %v", tc.t, got, tc.open)
		}
	}
}

func TestBlockModeCrossingMidnight(t *testing.T) {
	m := map[int][]Range{}
	for d := 0; d < 7; d++ {
		m[d] = []Range{{"22:00", "07:00"}}
	}
	c := cfg(ModeBlock, m)
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		t    time.Time
		open bool
	}{
		{at(0, 21, 59), true}, {at(0, 22, 0), false}, {at(1, 3, 0), false}, {at(1, 7, 0), true},
		{at(0, 6, 59), false}, // Sunday's range reaches into Monday
	} {
		if got := c.Open(tc.t); got != tc.open {
			t.Errorf("%v: open=%v want %v", tc.t, got, tc.open)
		}
	}
	next, ok := c.NextChange(at(0, 23, 0))
	if !ok || !next.Equal(at(1, 7, 0)) {
		t.Fatalf("next %v %v", next, ok)
	}
}

func TestUntilMidnight(t *testing.T) {
	c := cfg(ModeAllow, map[int][]Range{0: {{"20:00", "00:00"}}})
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	if !c.Open(at(0, 23, 59)) || c.Open(at(1, 0, 0)) {
		t.Fatal("20:00-00:00 must run to midnight")
	}
}

func TestNextChange(t *testing.T) {
	c := cfg(ModeAllow, weekdays("09:00", "18:00"))
	// Friday evening: closed until Monday 09:00.
	next, ok := c.NextChange(at(4, 19, 0))
	if !ok || !next.Equal(at(7, 9, 0)) {
		t.Fatalf("next %v %v", next, ok)
	}
	// Open now: the next change is the close.
	next, ok = c.NextChange(at(0, 10, 0))
	if !ok || !next.Equal(at(0, 18, 0)) {
		t.Fatalf("next %v", next)
	}
	// Adjacent ranges do not count as a change.
	c = cfg(ModeAllow, map[int][]Range{0: {{"09:00", "12:00"}, {"12:00", "13:00"}}})
	next, _ = c.NextChange(at(0, 10, 0))
	if !next.Equal(at(0, 13, 0)) {
		t.Fatalf("adjacent: %v", next)
	}
	// Off: never changes.
	if _, ok := Default().NextChange(at(0, 0, 0)); ok {
		t.Fatal("off config changes")
	}
}

func TestNextChangeAcrossDST(t *testing.T) {
	loc, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Skip("no tzdata")
	}
	c := cfg(ModeAllow, map[int][]Range{0: {{"09:00", "18:00"}}}) // Mondays
	// Saturday before the 2027-03-28 (Sunday) spring-forward.
	from := time.Date(2027, 3, 27, 12, 0, 0, 0, loc)
	next, ok := c.NextChange(from)
	want := time.Date(2027, 3, 29, 9, 0, 0, 0, loc)
	if !ok || !next.Equal(want) {
		t.Fatalf("next %v want %v", next, want)
	}
}

func TestValidate(t *testing.T) {
	bad := []struct {
		name string
		c    Config
		want string
	}{
		{"mode", func() Config { c := Default(); c.Mode = "x"; return c }(), "mode"},
		{"format", cfg(ModeAllow, map[int][]Range{0: {{"9:00", "18:00"}}}), "time"},
		{"hour", cfg(ModeAllow, map[int][]Range{0: {{"24:00", "18:00"}}}), "time"},
		{"empty range", cfg(ModeAllow, map[int][]Range{0: {{"09:00", "09:00"}}}), "empty"},
		{"overlap", cfg(ModeAllow, map[int][]Range{0: {{"09:00", "12:00"}, {"11:00", "13:00"}}}), "overlap"},
		{"overlap across midnight", cfg(ModeAllow, map[int][]Range{0: {{"22:00", "06:00"}}, 1: {{"05:00", "08:00"}}}), "overlap"},
		{"overlap sunday into monday", cfg(ModeAllow, map[int][]Range{6: {{"22:00", "06:00"}}, 0: {{"05:00", "08:00"}}}), "overlap"},
		{"too many", cfg(ModeAllow, map[int][]Range{0: {{"01:00", "02:00"}, {"02:00", "03:00"}, {"03:00", "04:00"}, {"04:00", "05:00"}, {"05:00", "06:00"}, {"06:00", "07:00"}, {"07:00", "08:00"}}}), "at most 6"},
		{"allow without ranges", cfg(ModeAllow, nil), "at least one"},
	}
	for _, b := range bad {
		err := b.c.Validate()
		if err == nil || !strings.Contains(err.Error(), b.want) {
			t.Errorf("%s: %v", b.name, err)
		}
	}
	// Block mode without ranges is valid (never closed), and so is a disabled allow config.
	if err := cfg(ModeBlock, nil).Validate(); err != nil {
		t.Fatal(err)
	}
	off := cfg(ModeAllow, nil)
	off.Enabled = false
	if err := off.Validate(); err != nil {
		t.Fatal(err)
	}
}

type mem map[string]string

func (m mem) GetSetting(_ context.Context, k string) (string, bool, error) {
	if v, ok := m["!err"]; ok {
		return "", false, errors.New(v)
	}
	v, ok := m[k]
	return v, ok, nil
}
func (m mem) SetSetting(_ context.Context, k, v string) error { m[k] = v; return nil }

func TestLoadSave(t *testing.T) {
	ctx := context.Background()
	s := mem{}
	if c := Load(ctx, s); c.Enabled {
		t.Fatal("missing must be off")
	}
	c := cfg(ModeAllow, weekdays("09:00", "18:00"))
	c.Queue = true
	if err := Save(ctx, s, c); err != nil {
		t.Fatal(err)
	}
	got := Load(ctx, s)
	if !got.Enabled || !got.Queue || len(got.Days[0]) != 1 || got.Days[6] == nil {
		t.Fatalf("%+v", got)
	}
	if err := Save(ctx, s, cfg(ModeAllow, map[int][]Range{0: {{"x", "y"}}})); err == nil {
		t.Fatal("invalid saved")
	}
	// Unreadable or corrupt: closed (fail closed), with no reopening time.
	for _, bad := range []mem{{"!err": "boom"}, {SettingKey: "{"}} {
		c := Load(ctx, bad)
		if c.Open(at(0, 12, 0)) || !c.Broken() {
			t.Fatal("broken config must be closed")
		}
		if _, ok := c.NextChange(at(0, 12, 0)); ok {
			t.Fatal("broken config reopens")
		}
	}
}

func TestStateAndMessage(t *testing.T) {
	c := cfg(ModeAllow, weekdays("09:00", "18:00"))
	st := c.StateAt(at(4, 19, 0))
	if !st.Enabled || st.Open || st.Until == nil || !st.Until.Equal(at(7, 9, 0)) {
		t.Fatalf("%+v", st)
	}
	msg := ClosedMessage(st)
	want := "Sending is paused by quiet hours until 09:00 (" + ZoneName(*st.Until) + ") on Mon 2027-01-04 (2027-01-04T09:00:00+03:00). Do not retry before then."
	if msg != want {
		t.Fatalf("got  %q\nwant %q", msg, want)
	}
	if m := ClosedMessage(State{Enabled: true}); !strings.Contains(m, "no reopening time") || !strings.Contains(m, "Do not retry") {
		t.Fatal(m)
	}
}

func TestZoneName(t *testing.T) {
	loc, err := time.LoadLocation("Europe/Istanbul")
	if err != nil {
		t.Skip("no tzdata:", err)
	}
	if n := ZoneName(time.Date(2027, 1, 4, 9, 0, 0, 0, loc)); n != "Europe/Istanbul" {
		t.Fatal(n)
	}
	t.Setenv("TZ", "Europe/Istanbul")
	if n := ZoneName(time.Date(2027, 1, 4, 9, 0, 0, 0, time.Local)); n != "Europe/Istanbul" {
		t.Fatal(n)
	}
	if n := ZoneName(time.Date(2027, 1, 4, 9, 0, 0, 0, time.FixedZone("", 3*3600))); n == "" {
		t.Fatal("empty zone name")
	}
}
