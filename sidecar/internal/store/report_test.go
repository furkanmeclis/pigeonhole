package store

import (
	"strings"
	"testing"
	"time"
)

func TestReportRows(t *testing.T) {
	db, _ := openTemp(t)
	base := time.UnixMilli(1_800_000_000_000).Truncate(ReportSlot)
	add := func(off time.Duration, e Entry) {
		e.TS = base.Add(off)
		if err := db.Audit(ctx, e); err != nil {
			t.Fatal(err)
		}
	}
	add(time.Minute, Entry{Actor: "bot", Action: "get_history", Target: "1@s.whatsapp.net", Result: "ok", Detail: "since=x; project=p; count=12; redacted=3"})
	add(2*time.Minute, Entry{Actor: "bot", Action: "get_history", Target: "1@s.whatsapp.net", Result: "ok", Detail: "count=5"})
	add(3*time.Minute, Entry{Actor: "bot", Action: "wait_for_messages", Target: "mon", Result: "ok", Detail: "events=7; dropped=0"})
	add(4*time.Minute, Entry{Actor: "bot", Action: "send_message", Target: "1@s.whatsapp.net", Result: "denied", Detail: "len=3; reason=quiet_hours"})
	add(5*time.Minute, Entry{Actor: "bot", Action: "queue.sent", Target: "1@s.whatsapp.net", Result: "ok", Detail: "queue=q_1 tool=send_reaction sent=X"})
	add(20*time.Minute, Entry{Actor: "bot", Action: "send_message", Target: "1@s.whatsapp.net", Result: "ok", Detail: "len=3; sent=A"})
	add(-time.Minute, Entry{Actor: "bot", Action: "send_message", Result: "ok"}) // before the range
	add(2*time.Hour, Entry{Actor: "bot", Action: "send_message", Result: "ok"})  // after it
	rows, err := db.ReportRows(ctx, base, base.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 5 {
		t.Fatalf("%d rows: %+v", len(rows), rows)
	}
	h := rows[0]
	if h.Action != "get_history" || h.Count != 2 || h.Read != 17 || h.Masked != 3 || !h.Slot.Equal(base) || !h.Last.Equal(base.Add(2*time.Minute)) {
		t.Fatalf("%+v", h)
	}
	var quiet, queued, later bool
	for _, r := range rows {
		switch {
		case r.Action == "wait_for_messages" && r.Read != 7:
			t.Fatalf("%+v", r)
		case r.Action == "send_message" && r.Result == "denied":
			quiet = r.Quiet
		case r.Action == "queue.sent":
			queued = r.Tool == "send_reaction"
		case r.Action == "send_message" && r.Result == "ok":
			later = r.Slot.Equal(base.Add(ReportSlot)) && !r.Quiet
		}
	}
	if !quiet || !queued || !later {
		t.Fatalf("quiet=%t queued=%t later=%t", quiet, queued, later)
	}
	var plan string
	db.R.QueryRow(`EXPLAIN QUERY PLAN `+reportQuery, 0, 1).Scan(new(int), new(int), new(int), &plan)
	if !strings.Contains(plan, "audit_ts") {
		t.Fatalf("report does not use the ts index: %s", plan)
	}
}
