package control

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/furkanmeclis/pigeonhole/sidecar/internal/report"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/store"
)

func TestReport_Endpoint(t *testing.T) {
	e := newAPIEnv(t)
	ctx := context.Background()
	now := time.Now()
	for _, en := range []store.Entry{
		{TS: now, Actor: "bot", Action: "get_history", Target: "1@s.whatsapp.net", Result: "ok", Detail: "count=9; redacted=1"},
		{TS: now, Actor: "bot", Action: "send_message", Target: "1@s.whatsapp.net", Result: "ok", Detail: "len=4"},
		{TS: now.AddDate(0, 0, -3), Actor: "bot", Action: "send_message", Target: "1@s.whatsapp.net", Result: "ok"},
	} {
		if err := e.db.Audit(ctx, en); err != nil {
			t.Fatal(err)
		}
	}
	var rep report.Report
	e.ok("GET", "/api/report?range=today", nil, &rep)
	if rep.Bucket != "hour" || rep.Totals.Read != 9 || rep.Totals.Sent != 1 || rep.Totals.Masked != 1 || rep.Totals.Agents != 1 || len(rep.Chats) != 1 {
		t.Fatalf("%+v", rep.Totals)
	}
	e.ok("GET", "/api/report?range=7d", nil, &rep)
	if rep.Bucket != "day" || len(rep.Buckets) != 7 || rep.Totals.Sent != 2 {
		t.Fatalf("%+v", rep)
	}
	day := now.Format("2006-01-02")
	e.ok("GET", "/api/report?range=custom&from="+day+"&to="+day, nil, &rep)
	if rep.Totals.Sent != 1 {
		t.Fatalf("%+v", rep.Totals)
	}
	for _, q := range []string{"range=month", "range=custom&from=2026-01-02&to=2026-01-01", "range=custom&from=x"} {
		if code, _ := e.req("GET", "/api/report?"+q, nil, nil); code != 400 {
			t.Fatalf("%s: %d", q, code)
		}
	}
}

func TestReport_DailyNotification(t *testing.T) {
	e := newAPIEnv(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	lines := (&extEnv{apiEnv: e}).events(ctx)
	var clock time.Time
	e.api.d.Clock = func() time.Time { return clock }
	day := time.Now().In(time.Local)
	at := func(h, m int) time.Time { return time.Date(day.Year(), day.Month(), day.Day(), h, m, 0, 0, time.Local) }

	var cfg ReportNotify
	e.ok("GET", "/api/report/notify", nil, &cfg)
	if cfg.Enabled || cfg.Time != "21:00" {
		t.Fatalf("default %+v", cfg)
	}
	if code, _ := e.req("PUT", "/api/report/notify", map[string]any{"enabled": true, "time": "25:00"}, nil); code != 400 {
		t.Fatal("bad time accepted")
	}
	e.ok("PUT", "/api/report/notify", map[string]any{"enabled": true, "time": "18:30"}, &cfg)
	if a := e.lastAudit("settings.report"); !strings.Contains(a.Detail, "18:30") {
		t.Fatalf("%+v", a)
	}
	e.db.Audit(context.Background(), store.Entry{TS: at(10, 0), Actor: "bot", Action: "send_message", Target: "1@s.whatsapp.net", Result: "ok"})

	clock = at(18, 29)
	e.api.TickReport(ctx) // not yet
	clock = at(18, 31)
	e.api.TickReport(ctx)
	e.api.TickReport(ctx) // once a day
	waitFor(t, lines, "event: daily_report")
	data := waitFor(t, lines, "data: ")
	if !strings.Contains(data, `"sent":1`) || strings.Contains(data, "1@s.whatsapp.net") {
		t.Fatalf("%s", data)
	}
	// Only once: the next event is the marker, not another summary.
	e.api.PublishQueue()
	for l := waitFor(t, lines, "event: "); l != "event: send_queue"; l = waitFor(t, lines, "event: ") {
		if l == "event: daily_report" {
			t.Fatal("summary sent twice")
		}
	}
	v, _, _ := e.db.GetSetting(context.Background(), reportNotifiedKey)
	if v != at(0, 0).Format("2006-01-02") {
		t.Fatalf("not recorded: %q", v)
	}
}
