package store

import (
	"context"
	"time"
)

// Entry is one audit record.
type Entry struct {
	ID     int64
	TS     time.Time
	Actor  string
	Action string
	Target string
	Result string
	Detail string
}

// AuditFilter narrows ListAudit. Limit defaults to 100, max 1000.
type AuditFilter struct {
	Limit  int
	Actor  string
	Action string
	Target string    // exact target, e.g. a chat JID
	Before time.Time // only entries strictly older than this
}

// Audit appends an entry (TS defaults to now).
func (d *DB) Audit(ctx context.Context, e Entry) error {
	if e.TS.IsZero() {
		e.TS = time.Now()
	}
	res, err := d.W.ExecContext(ctx, `INSERT INTO audit(ts,actor,action,target,result,detail) VALUES (?,?,?,?,?,?)`,
		ms(e.TS), e.Actor, e.Action, e.Target, e.Result, e.Detail)
	if err != nil {
		return err
	}
	e.ID, _ = res.LastInsertId()
	e.TS = fromMS(ms(e.TS))
	d.fireAudit(e)
	return nil
}

// ListAudit returns entries newest first.
func (d *DB) ListAudit(ctx context.Context, f AuditFilter) ([]Entry, error) {
	if f.Limit <= 0 {
		f.Limit = 100
	}
	if f.Limit > 1000 {
		f.Limit = 1000
	}
	q := `SELECT id,ts,actor,action,target,result,detail FROM audit WHERE 1=1`
	var args []any
	if f.Actor != "" {
		q += ` AND actor=?`
		args = append(args, f.Actor)
	}
	if f.Action != "" {
		q += ` AND action=?`
		args = append(args, f.Action)
	}
	if f.Target != "" {
		q += ` AND target=?`
		args = append(args, f.Target)
	}
	if !f.Before.IsZero() {
		q += ` AND ts<?`
		args = append(args, ms(f.Before))
	}
	q += ` ORDER BY ts DESC, id DESC LIMIT ?`
	args = append(args, f.Limit)
	rows, err := d.R.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Entry
	for rows.Next() {
		var e Entry
		var t int64
		if err := rows.Scan(&e.ID, &t, &e.Actor, &e.Action, &e.Target, &e.Result, &e.Detail); err != nil {
			return nil, err
		}
		e.TS = fromMS(t)
		out = append(out, e)
	}
	return out, rows.Err()
}
