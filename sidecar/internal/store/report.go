package store

import (
	"context"
	"strconv"
	"time"
)

// ReportSlot is the time granularity of ReportRows: 15 minutes, so every time zone's hours
// (including those with 30 and 45 minute offsets) are made of whole slots.
const ReportSlot = 15 * time.Minute

// ReportRow is one group of audit rows: the same slot, actor, action, target, result and kind.
// Only counts and numbers the audit detail already holds; never message content.
type ReportRow struct {
	Slot   time.Time // start of the 15 minute slot
	Actor  string
	Action string
	Target string
	Result string
	// Quiet is set for sends refused by quiet hours.
	Quiet bool
	// Tool is the queued tool for queue.* rows ("" otherwise).
	Tool  string
	Count int
	// Read is the number of messages the calls returned (get_history count, wait_for_messages
	// events, open_monitor replayed).
	Read int
	// Masked is the number of values masked (redacted=).
	Masked int
	Last   time.Time
}

// num extracts the integer after key= in the audit detail (0 when absent). SQLite's CAST
// takes the leading integer of "12; since=…".
func num(key string) string {
	return `(CASE WHEN instr(detail,'` + key + `=')>0 THEN CAST(substr(detail, instr(detail,'` + key + `=')+` +
		strconv.Itoa(len(key)+1) + `) AS INTEGER) ELSE 0 END)`
}

var reportQuery = `SELECT ts/` + strconv.Itoa(int(ReportSlot/time.Millisecond)) + ` AS slot, actor, action, target, result,
	(detail LIKE '%reason=quiet\_hours%' ESCAPE '\') AS quiet,
	(CASE WHEN action LIKE 'queue.%' THEN
		(CASE WHEN detail LIKE '%tool=send\_message%' ESCAPE '\' THEN 'send_message'
		      WHEN detail LIKE '%tool=send\_reaction%' ESCAPE '\' THEN 'send_reaction'
		      WHEN detail LIKE '%tool=send\_media%' ESCAPE '\' THEN 'send_media'
		      WHEN detail LIKE '%tool=mark\_read%' ESCAPE '\' THEN 'mark_read' ELSE '' END)
	 ELSE '' END) AS tool,
	COUNT(*),
	SUM(CASE action WHEN 'get_history' THEN ` + num("count") + `
		WHEN 'wait_for_messages' THEN ` + num("events") + `
		WHEN 'open_monitor' THEN ` + num("replayed") + ` ELSE 0 END),
	SUM(` + num("redacted") + `),
	MAX(ts)
FROM audit WHERE ts>=? AND ts<?
GROUP BY slot, actor, action, target, result, quiet, tool
ORDER BY slot`

// ReportRows groups the audit rows in [from, to) for the activity report. It reads the audit
// log through its ts index.
func (d *DB) ReportRows(ctx context.Context, from, to time.Time) ([]ReportRow, error) {
	rows, err := d.R.QueryContext(ctx, reportQuery, ms(from), ms(to))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ReportRow
	for rows.Next() {
		var r ReportRow
		var slot, last int64
		var quiet int
		if err := rows.Scan(&slot, &r.Actor, &r.Action, &r.Target, &r.Result, &quiet, &r.Tool, &r.Count, &r.Read, &r.Masked, &last); err != nil {
			return nil, err
		}
		r.Slot = fromMS(slot * int64(ReportSlot/time.Millisecond))
		r.Quiet = quiet != 0
		r.Last = fromMS(last)
		out = append(out, r)
	}
	return out, rows.Err()
}
