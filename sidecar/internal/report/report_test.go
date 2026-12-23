package report

import (
	"testing"
	"time"

	"github.com/furkanmeclis/pigeonhole/sidecar/internal/store"
)

func TestRangeFor(t *testing.T) {
	loc := time.FixedZone("X", 3*3600)
	now := time.Date(2026, 12, 22, 15, 4, 0, 0, loc)
	day := func(d int) time.Time { return time.Date(2026, 12, d, 0, 0, 0, 0, loc) }
	cases := []struct {
		name, from, to string
		want           Range
	}{
		{"today", "", "", Range{day(22), day(23), true}},
		{"", "", "", Range{day(22), day(23), true}},
		{"yesterday", "", "", Range{day(21), day(22), true}},
		{"7d", "", "", Range{day(16), day(23), false}},
		{"custom", "2026-12-01", "2026-12-01", Range{day(1), day(2), true}},
		{"custom", "2026-12-01", "2026-12-10", Range{day(1), day(11), false}},
	}
	for _, c := range cases {
		got, err := RangeFor(c.name, c.from, c.to, now)
		if err != nil || !got.From.Equal(c.want.From) || !got.To.Equal(c.want.To) || got.Hourly != c.want.Hourly {
			t.Fatalf("%s %s %s: %+v %v", c.name, c.from, c.to, got, err)
		}
	}
	for _, bad := range [][3]string{{"week", "", ""}, {"custom", "x", "2026-12-01"}, {"custom", "2026-12-02", "2026-12-01"}, {"custom", "2026-01-01", "2026-12-01"}} {
		if _, err := RangeFor(bad[0], bad[1], bad[2], now); err == nil {
			t.Fatalf("%v accepted", bad)
		}
	}
}

func TestBuild(t *testing.T) {
	loc := time.FixedZone("X", 3*3600)
	r := Range{time.Date(2026, 12, 22, 0, 0, 0, 0, loc), time.Date(2026, 12, 23, 0, 0, 0, 0, loc), true}
	at := func(h, m int) time.Time { return time.Date(2026, 12, 22, h, m, 0, 0, loc) }
	chat, other := "1@s.whatsapp.net", "2@g.us"
	rows := []store.ReportRow{
		{Slot: at(9, 0), Actor: "bot", Action: "hello", Result: "ok", Count: 1, Last: at(9, 1)},
		{Slot: at(9, 0), Actor: "bot", Action: "get_history", Target: chat, Result: "ok", Count: 2, Read: 30, Masked: 2, Last: at(9, 5)},
		{Slot: at(9, 15), Actor: "bot", Action: "wait_for_messages", Target: "mon_1", Result: "ok", Count: 4, Read: 11, Last: at(9, 20)},
		{Slot: at(10, 0), Actor: "bot", Action: "send_message", Target: chat, Result: "ok", Count: 3, Last: at(10, 2)},
		{Slot: at(10, 0), Actor: "bot", Action: "send_reaction", Target: chat, Result: "ok", Count: 1, Last: at(10, 3)},
		{Slot: at(10, 0), Actor: "bot", Action: "mark_read", Target: chat, Result: "ok", Count: 1, Last: at(10, 3)},
		{Slot: at(22, 0), Actor: "bot", Action: "send_message", Target: chat, Result: "denied", Quiet: true, Count: 2, Last: at(22, 1)},
		{Slot: at(22, 0), Actor: "bot", Action: "queue.add", Target: chat, Result: "queued", Tool: "send_message", Count: 1, Last: at(22, 1)},
		{Slot: at(23, 45), Actor: "bot", Action: "queue.sent", Target: other, Result: "ok", Tool: "send_media", Count: 1, Last: at(23, 50)},
		{Slot: at(11, 0), Actor: "reader", Action: "get_history", Target: other, Result: "ok", Count: 1, Read: 4, Last: at(11, 0)},
		{Slot: at(11, 0), Actor: "reader", Action: "send_message", Target: other, Result: "denied", Count: 1, Last: at(11, 0)},
		{Slot: at(11, 0), Actor: "anonymous", Action: "hello", Result: "denied", Count: 5, Last: at(11, 0)},
		{Slot: at(12, 0), Actor: "idle", Action: "hello", Result: "denied", Count: 1, Last: at(12, 0)},
		{Slot: at(12, 0), Actor: "system", Action: "keyword.alert", Target: chat, Result: "ok", Count: 2, Last: at(12, 0)},
		{Slot: at(12, 0), Actor: "extension:transcribe", Action: "transcribe.run", Target: chat, Result: "ok", Count: 3, Last: at(12, 0)},
		{Slot: at(12, 0), Actor: "extension:transcribe", Action: "transcribe.run", Target: chat, Result: "error", Count: 1, Last: at(12, 0)},
		{Slot: at(12, 0), Actor: "owner", Action: "settings.quiet", Result: "ok", Count: 1, Last: at(12, 0)},
		{Slot: r.To, Actor: "bot", Action: "send_message", Result: "ok", Count: 9, Last: r.To},
	}
	rep := Build(rows, r)
	want := Totals{Agents: 2, Read: 45, Sent: 4, Reactions: 1, MarkRead: 1, Alerts: 2,
		Denied: 7, QuietRefused: 2, Queued: 1, Transcriptions: 3, Masked: 2}
	want.Calls = 1 + 2 + 4 + 3 + 1 + 1 + 2 + 1 + 1 + 5 + 1 // tool calls only
	if rep.Totals != want {
		t.Fatalf("totals\n got %+v\nwant %+v", rep.Totals, want)
	}
	if rep.Bucket != "hour" || len(rep.Buckets) != 24 {
		t.Fatalf("%s %d", rep.Bucket, len(rep.Buckets))
	}
	if b := rep.Buckets[9]; b.Read != 41 || !b.Start.Equal(at(9, 0)) {
		t.Fatalf("%+v", b)
	}
	if b := rep.Buckets[10]; b.Sent != 3 || b.Reactions != 1 {
		t.Fatalf("%+v", b)
	}
	if b := rep.Buckets[23]; b.Sent != 1 {
		t.Fatalf("%+v", b)
	}
	if b := rep.Buckets[11]; b.Denied != 6 {
		t.Fatalf("%+v", b)
	}
	if len(rep.Agents) != 3 || rep.Agents[0].Name != "bot" || rep.Agents[0].Sent != 4 || rep.Agents[0].Read != 41 || rep.Agents[0].Masked != 2 || !rep.Agents[0].Last.Equal(at(23, 50)) {
		t.Fatalf("%+v", rep.Agents)
	}
	if s := rep.Agents[0].Series; len(s) != 24 || s[9] != 7 || s[10] != 5 || s[22] != 2 || sum(s) != rep.Agents[0].Calls {
		t.Fatalf("series %v (calls %d)", s, rep.Agents[0].Calls)
	}
	if len(rep.Chats) != 2 || rep.Chats[0].Chat != chat || rep.Chats[0].Read != 30 || rep.Chats[0].Sent != 3 || rep.Chats[0].Alerts != 2 || rep.Chats[1].Sent != 1 {
		t.Fatalf("%+v", rep.Chats)
	}
}

func TestBuildDaily(t *testing.T) {
	loc := time.FixedZone("X", -5*3600)
	now := time.Date(2026, 12, 22, 8, 0, 0, 0, loc)
	r, _ := RangeFor("7d", "", "", now)
	rows := []store.ReportRow{
		{Slot: time.Date(2026, 12, 16, 0, 0, 0, 0, loc), Actor: "a", Action: "send_message", Result: "ok", Count: 1},
		{Slot: time.Date(2026, 12, 22, 7, 45, 0, 0, loc).UTC(), Actor: "a", Action: "send_message", Result: "ok", Count: 2},
	}
	rep := Build(rows, r)
	if rep.Bucket != "day" || len(rep.Buckets) != 7 || rep.Buckets[0].Sent != 1 || rep.Buckets[6].Sent != 2 {
		t.Fatalf("%+v", rep.Buckets)
	}
}

func sum(xs []int) int {
	n := 0
	for _, x := range xs {
		n += x
	}
	return n
}
