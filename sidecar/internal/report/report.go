// Package report builds the owner's activity report from the audit log: how many agents were
// active, how many messages they read and sent, alerts, refusals and so on, per hour or day,
// per agent and per chat. Counts only: never message content, and no AI.
package report

import (
	"errors"
	"sort"
	"strings"
	"time"

	"github.com/furkanmeclis/pigeonhole/sidecar/internal/store"
)

// MaxDays bounds a custom range.
const MaxDays = 92

// MaxChats bounds the per-chat rows (the busiest first).
const MaxChats = 50

// Range is a report period: [From, To) in local time, from local midnight to local midnight.
type Range struct {
	From, To time.Time
	// Hourly buckets for a single day, daily buckets otherwise.
	Hourly bool
}

func midnight(t time.Time) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, t.Location())
}

// RangeFor resolves "today", "yesterday", "7d" (the last 7 days including today) and "custom"
// (from and to are YYYY-MM-DD local dates, both included) at now.
func RangeFor(name, from, to string, now time.Time) (Range, error) {
	today := midnight(now)
	day := func(t time.Time, n int) time.Time {
		return time.Date(t.Year(), t.Month(), t.Day()+n, 0, 0, 0, 0, t.Location())
	}
	switch name {
	case "", "today":
		return Range{today, day(today, 1), true}, nil
	case "yesterday":
		return Range{day(today, -1), today, true}, nil
	case "7d":
		return Range{day(today, -6), day(today, 1), false}, nil
	case "custom":
		f, err1 := time.ParseInLocation("2006-01-02", from, now.Location())
		t, err2 := time.ParseInLocation("2006-01-02", to, now.Location())
		if err1 != nil || err2 != nil {
			return Range{}, errors.New("from and to must be dates (YYYY-MM-DD)")
		}
		if t.Before(f) {
			return Range{}, errors.New("to must not be before from")
		}
		end := day(t, 1)
		if end.Sub(f) > MaxDays*24*time.Hour+2*time.Hour {
			return Range{}, errors.New("a report covers at most 92 days")
		}
		return Range{f, end, !day(f, 1).Before(end)}, nil
	}
	return Range{}, errors.New("range must be today, yesterday, 7d or custom")
}

// Totals are the summary cards.
type Totals struct {
	Agents         int `json:"agents"`
	Calls          int `json:"calls"`
	Read           int `json:"read"`
	Sent           int `json:"sent"`
	Reactions      int `json:"reactions"`
	MarkRead       int `json:"mark_read"`
	Alerts         int `json:"alerts"`
	Denied         int `json:"denied"`
	QuietRefused   int `json:"quiet_refused"`
	Queued         int `json:"queued"`
	Transcriptions int `json:"transcriptions"`
	Masked         int `json:"masked"`
}

// Bucket is one hour or day of the chart.
type Bucket struct {
	Start     time.Time `json:"start"`
	Read      int       `json:"read"`
	Sent      int       `json:"sent"`
	Reactions int       `json:"reactions"`
	Alerts    int       `json:"alerts"`
	Denied    int       `json:"denied"`
}

// Agent is one agent's activity.
type Agent struct {
	Name      string    `json:"name"`
	Calls     int       `json:"calls"`
	Read      int       `json:"read"`
	Sent      int       `json:"sent"`
	Reactions int       `json:"reactions"`
	Denied    int       `json:"denied"`
	Masked    int       `json:"masked"`
	Last      time.Time `json:"last"`
	// Series is the agent's tool calls per bucket, in the order of Report.Buckets (for the
	// sparklines on the Agents and Report pages).
	Series []int `json:"series"`
}

// Chat is one chat's activity (by its JID; the UI names it).
type Chat struct {
	Chat      string    `json:"chat"`
	Read      int       `json:"read"`
	Sent      int       `json:"sent"`
	Reactions int       `json:"reactions"`
	Alerts    int       `json:"alerts"`
	Calls     int       `json:"calls"`
	Last      time.Time `json:"last"`
}

// Report is the whole report.
type Report struct {
	From    time.Time `json:"from"`
	To      time.Time `json:"to"`
	Bucket  string    `json:"bucket"` // "hour" | "day"
	Totals  Totals    `json:"totals"`
	Buckets []Bucket  `json:"buckets"`
	Agents  []Agent   `json:"agents"`
	Chats   []Chat    `json:"chats"`
}

// tools are the MCP tools agents call (their audit rows carry the agent's name as actor).
var tools = map[string]bool{
	"hello": true, "list_projects": true, "open_monitor": true, "wait_for_messages": true,
	"close_monitor": true, "get_history": true, "fetch_history": true, "get_media": true,
	"get_transcript": true, "transcribe": true, "send_message": true, "send_reaction": true,
	"send_media": true, "mark_read": true,
}

// what a successful send counts as ("" = not a send).
func sendKind(action, tool string) string {
	if action == "queue.sent" {
		action = tool
	}
	switch action {
	case "send_message", "send_media":
		return "sent"
	case "send_reaction":
		return "reaction"
	case "mark_read":
		return "mark_read"
	}
	return ""
}

// Build turns grouped audit rows into the report.
func Build(rows []store.ReportRow, r Range) Report {
	rep := Report{From: r.From, To: r.To, Bucket: "day"}
	step := func(t time.Time) time.Time {
		return time.Date(t.Year(), t.Month(), t.Day()+1, 0, 0, 0, 0, t.Location())
	}
	if r.Hourly {
		rep.Bucket = "hour"
		// Wall-clock hours; a DST day has 23 or 25 of them.
		step = func(t time.Time) time.Time { return t.Add(time.Hour) }
	}
	for t := r.From; t.Before(r.To); t = step(t) {
		rep.Buckets = append(rep.Buckets, Bucket{Start: t})
	}
	bucketIndex := func(t time.Time) int {
		return sort.Search(len(rep.Buckets), func(i int) bool { return rep.Buckets[i].Start.After(t) }) - 1
	}
	agents := map[string]*Agent{}
	active := map[string]bool{}
	chats := map[string]*Chat{}
	for _, row := range rows {
		if row.Slot.Before(r.From) || !row.Slot.Before(r.To) {
			continue
		}
		bi := bucketIndex(row.Slot)
		var b *Bucket
		if bi >= 0 {
			b = &rep.Buckets[bi]
		}
		ok := row.Result == "ok"
		isTool := tools[row.Action]
		byAgent := (isTool || strings.HasPrefix(row.Action, "queue.")) && row.Actor != "anonymous" && row.Actor != ""
		var ag *Agent
		if byAgent {
			if ag = agents[row.Actor]; ag == nil {
				ag = &Agent{Name: row.Actor, Series: make([]int, len(rep.Buckets))}
				agents[row.Actor] = ag
			}
			if row.Last.After(ag.Last) {
				ag.Last = row.Last
			}
		}
		var ch *Chat
		if strings.Contains(row.Target, "@") && (isTool || row.Action == "queue.sent" || row.Action == "keyword.alert") {
			if ch = chats[row.Target]; ch == nil {
				ch = &Chat{Chat: row.Target}
				chats[row.Target] = ch
			}
			if row.Last.After(ch.Last) {
				ch.Last = row.Last
			}
		}
		if isTool {
			rep.Totals.Calls += row.Count
			if ag != nil {
				ag.Calls += row.Count
				if bi >= 0 {
					ag.Series[bi] += row.Count
				}
			}
			if ch != nil {
				ch.Calls += row.Count
			}
			if ok && ag != nil {
				active[row.Actor] = true
			}
		}
		if ok && row.Read > 0 {
			rep.Totals.Read += row.Read
			if b != nil {
				b.Read += row.Read
			}
			if ag != nil {
				ag.Read += row.Read
			}
			if ch != nil {
				ch.Read += row.Read
			}
		}
		rep.Totals.Masked += row.Masked
		if ag != nil {
			ag.Masked += row.Masked
		}
		if ok && (isTool || row.Action == "queue.sent") {
			if row.Action == "queue.sent" && ag != nil {
				active[row.Actor] = true
			}
			switch sendKind(row.Action, row.Tool) {
			case "sent":
				rep.Totals.Sent += row.Count
				if b != nil {
					b.Sent += row.Count
				}
				if ag != nil {
					ag.Sent += row.Count
				}
				if ch != nil {
					ch.Sent += row.Count
				}
			case "reaction":
				rep.Totals.Reactions += row.Count
				if b != nil {
					b.Reactions += row.Count
				}
				if ag != nil {
					ag.Reactions += row.Count
				}
				if ch != nil {
					ch.Reactions += row.Count
				}
			case "mark_read":
				rep.Totals.MarkRead += row.Count
			}
		}
		switch {
		case row.Quiet:
			rep.Totals.QuietRefused += row.Count
		case row.Result == "denied":
			rep.Totals.Denied += row.Count
			if b != nil {
				b.Denied += row.Count
			}
			if ag != nil {
				ag.Denied += row.Count
			}
		}
		switch row.Action {
		case "queue.add":
			rep.Totals.Queued += row.Count
		case "keyword.alert":
			rep.Totals.Alerts += row.Count
			if b != nil {
				b.Alerts += row.Count
			}
			if ch != nil {
				ch.Alerts += row.Count
			}
		case "transcribe.run":
			if ok {
				rep.Totals.Transcriptions += row.Count
			}
		}
	}
	rep.Totals.Agents = len(active)
	rep.Agents = []Agent{}
	for _, a := range agents {
		rep.Agents = append(rep.Agents, *a)
	}
	sort.Slice(rep.Agents, func(i, j int) bool {
		a, b := rep.Agents[i], rep.Agents[j]
		if a.Calls != b.Calls {
			return a.Calls > b.Calls
		}
		return a.Name < b.Name
	})
	rep.Chats = []Chat{}
	for _, c := range chats {
		rep.Chats = append(rep.Chats, *c)
	}
	sort.Slice(rep.Chats, func(i, j int) bool {
		a, b := rep.Chats[i], rep.Chats[j]
		wa, wb := a.Read+a.Sent+a.Reactions+a.Alerts+a.Calls, b.Read+b.Sent+b.Reactions+b.Alerts+b.Calls
		if wa != wb {
			return wa > wb
		}
		return a.Chat < b.Chat
	})
	if len(rep.Chats) > MaxChats {
		rep.Chats = rep.Chats[:MaxChats]
	}
	return rep
}
