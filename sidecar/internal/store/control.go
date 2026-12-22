package store

import (
	"context"
	"database/sql"
)

// UnarchiveProject makes an archived project active again. ErrNotFound if no such project.
func (d *DB) UnarchiveProject(ctx context.Context, id string) error {
	return d.execOne(ctx, `UPDATE projects SET archived=0 WHERE id=?`, id)
}

// SetProjectNotes replaces a project's free-text notes. ErrNotFound if no such project.
func (d *DB) SetProjectNotes(ctx context.Context, id, notes string) error {
	return d.execOne(ctx, `UPDATE projects SET notes=? WHERE id=?`, notes, id)
}

func (d *DB) execOne(ctx context.Context, q string, args ...any) error {
	res, err := d.W.ExecContext(ctx, q, args...)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// ListAgents lists every agent (revoked ones included), oldest first, with their project ids.
func (d *DB) ListAgents(ctx context.Context) ([]Agent, error) {
	rows, err := d.R.QueryContext(ctx, `SELECT id,name,can_write,created_at,revoked_at FROM agents ORDER BY created_at, id`)
	if err != nil {
		return nil, err
	}
	var out []Agent
	idx := map[string]int{}
	for rows.Next() {
		var a Agent
		var cw int
		var created int64
		var revoked sql.NullInt64
		if err := rows.Scan(&a.ID, &a.Name, &cw, &created, &revoked); err != nil {
			rows.Close()
			return nil, err
		}
		a.CanWrite = cw == 1
		a.CreatedAt = fromMS(created)
		if revoked.Valid {
			t := fromMS(revoked.Int64)
			a.RevokedAt = &t
		}
		idx[a.ID] = len(out)
		out = append(out, a)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	prow, err := d.R.QueryContext(ctx, `SELECT agent_id, project_id FROM agent_projects ORDER BY agent_id, project_id`)
	if err != nil {
		return nil, err
	}
	defer prow.Close()
	for prow.Next() {
		var a, p string
		if err := prow.Scan(&a, &p); err != nil {
			return nil, err
		}
		if i, ok := idx[a]; ok {
			out[i].ProjectIDs = append(out[i].ProjectIDs, p)
		}
	}
	return out, prow.Err()
}

// OnAudit registers fn to be called (synchronously, in the inserting goroutine) after every
// successful audit insert, with ID and TS filled. fn MUST NOT block: fan out asynchronously.
func (d *DB) OnAudit(fn func(Entry)) {
	d.hookMu.Lock()
	d.auditHooks = append(d.auditHooks, fn)
	d.hookMu.Unlock()
}

func (d *DB) fireAudit(e Entry) {
	d.hookMu.Lock()
	hs := append(([]func(Entry))(nil), d.auditHooks...)
	d.hookMu.Unlock()
	for _, h := range hs {
		h(e)
	}
}
