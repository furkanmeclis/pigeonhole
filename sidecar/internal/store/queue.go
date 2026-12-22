package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// Queued send statuses.
const (
	QueuePending   = "pending"
	QueueSending   = "sending" // claimed by the sender; never listed or cancelled
	QueueSent      = "sent"
	QueueCancelled = "cancelled"
	QueueExpired   = "expired"
	QueueFailed    = "failed"
)

// ErrQueueFull means the per-agent or total cap on pending sends is reached.
var ErrQueueFull = errors.New("store: send queue full")

// QueuedSend is a send held back by quiet hours.
type QueuedSend struct {
	ID        string
	AgentID   string
	AgentName string // filled by reads
	Tool      string
	Chat      string
	// Payload is the request; nil in ListQueue, empty once final.
	Payload   []byte
	Size      int // payload size in bytes
	Status    string
	Reason    string
	CreatedAt time.Time
	ExpiresAt time.Time
}

// QueueSend stores a pending send. ErrQueueFull if the agent already has maxPerAgent pending
// sends or there are maxTotal in all.
func (d *DB) QueueSend(ctx context.Context, q QueuedSend, maxPerAgent, maxTotal int) (QueuedSend, error) {
	id, err := newID()
	if err != nil {
		return QueuedSend{}, err
	}
	tx, err := d.W.BeginTx(ctx, nil)
	if err != nil {
		return QueuedSend{}, err
	}
	defer tx.Rollback()
	var mine, all int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(SUM(agent_id=?),0) FROM send_queue WHERE status IN ('pending','sending')`, q.AgentID).Scan(&all, &mine); err != nil {
		return QueuedSend{}, err
	}
	if mine >= maxPerAgent || all >= maxTotal {
		return QueuedSend{}, ErrQueueFull
	}
	q.ID, q.Status, q.Size = "q_"+id[:20], QueuePending, len(q.Payload)
	if _, err := tx.ExecContext(ctx, `INSERT INTO send_queue(id,agent_id,tool,chat,payload,size,status,created_at,expires_at,updated_at) VALUES (?,?,?,?,?,?,?,?,?,?)`,
		q.ID, q.AgentID, q.Tool, q.Chat, q.Payload, q.Size, q.Status, ms(q.CreatedAt), ms(q.ExpiresAt), ms(q.CreatedAt)); err != nil {
		return QueuedSend{}, err
	}
	return q, tx.Commit()
}

const queueCols = `q.id,q.agent_id,COALESCE(a.name,''),q.tool,q.chat,q.size,q.status,q.reason,q.created_at,q.expires_at`

func scanQueued(r rowScanner, withPayload bool) (QueuedSend, error) {
	var q QueuedSend
	var c, e int64
	dest := []any{&q.ID, &q.AgentID, &q.AgentName, &q.Tool, &q.Chat, &q.Size, &q.Status, &q.Reason, &c, &e}
	if withPayload {
		dest = append(dest, &q.Payload)
	}
	if err := r.Scan(dest...); err != nil {
		return QueuedSend{}, err
	}
	q.CreatedAt, q.ExpiresAt = fromMS(c), fromMS(e)
	return q, nil
}

func (d *DB) queryQueue(ctx context.Context, db *sql.DB, where string, withPayload bool, args ...any) ([]QueuedSend, error) {
	cols := queueCols
	if withPayload {
		cols += ",q.payload"
	}
	rows, err := db.QueryContext(ctx, `SELECT `+cols+` FROM send_queue q LEFT JOIN agents a ON a.id=q.agent_id WHERE `+where+` ORDER BY q.created_at, q.rowid`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []QueuedSend
	for rows.Next() {
		q, err := scanQueued(rows, withPayload)
		if err != nil {
			return nil, err
		}
		out = append(out, q)
	}
	return out, rows.Err()
}

// ListQueue returns the pending sends, oldest first, without their payloads.
func (d *DB) ListQueue(ctx context.Context) ([]QueuedSend, error) {
	return d.queryQueue(ctx, d.R, `q.status='pending'`, false)
}

// PendingSends returns the pending sends with their payloads, oldest first.
func (d *DB) PendingSends(ctx context.Context) ([]QueuedSend, error) {
	return d.queryQueue(ctx, d.R, `q.status='pending'`, true)
}

// ClaimSend moves a pending send to sending; false if it is no longer pending.
func (d *DB) ClaimSend(ctx context.Context, id string, now time.Time) (bool, error) {
	res, err := d.W.ExecContext(ctx, `UPDATE send_queue SET status='sending', updated_at=? WHERE id=? AND status='pending'`, ms(now), id)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

// UnclaimSend puts a claimed send back (it will be tried again).
func (d *DB) UnclaimSend(ctx context.Context, id string, now time.Time) error {
	_, err := d.W.ExecContext(ctx, `UPDATE send_queue SET status='pending', updated_at=? WHERE id=? AND status='sending'`, ms(now), id)
	return err
}

// FinishSend records a final status and wipes the payload.
func (d *DB) FinishSend(ctx context.Context, id, status, reason string, now time.Time) error {
	_, err := d.W.ExecContext(ctx, `UPDATE send_queue SET status=?, reason=?, payload=x'', updated_at=? WHERE id=? AND status IN ('pending','sending')`,
		status, reason, ms(now), id)
	return err
}

// finishWhere marks every send matching where (on pending/sending rows) final and returns them.
func (d *DB) finishWhere(ctx context.Context, from, where, status, reason string, now time.Time, args ...any) ([]QueuedSend, error) {
	tx, err := d.W.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, `SELECT `+queueCols+` FROM send_queue q LEFT JOIN agents a ON a.id=q.agent_id WHERE q.status=? AND `+where+` ORDER BY q.created_at, q.rowid`,
		append([]any{from}, args...)...)
	if err != nil {
		return nil, err
	}
	var out []QueuedSend
	for rows.Next() {
		q, err := scanQueued(rows, false)
		if err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, q)
	}
	rows.Close()
	for i := range out {
		if _, err := tx.ExecContext(ctx, `UPDATE send_queue SET status=?, reason=?, payload=x'', updated_at=? WHERE id=?`, status, reason, ms(now), out[i].ID); err != nil {
			return nil, err
		}
		out[i].Status, out[i].Reason = status, reason
	}
	return out, tx.Commit()
}

// CancelSend cancels a pending send. ErrNotFound if it is not pending (unknown, already
// final, or being sent right now).
func (d *DB) CancelSend(ctx context.Context, id string, now time.Time) (QueuedSend, error) {
	qs, err := d.finishWhere(ctx, QueuePending, `q.id=?`, QueueCancelled, "", now, id)
	if err != nil {
		return QueuedSend{}, err
	}
	if len(qs) == 0 {
		return QueuedSend{}, ErrNotFound
	}
	return qs[0], nil
}

// ExpireSends marks pending sends whose expiry has passed as expired and returns them.
func (d *DB) ExpireSends(ctx context.Context, now time.Time) ([]QueuedSend, error) {
	return d.finishWhere(ctx, QueuePending, `q.expires_at<=?`, QueueExpired, "", now, ms(now))
}

// RecoverSends runs at startup: a send that was being sent when the process stopped may or may
// not have reached WhatsApp, so it is never retried; it is marked failed ("interrupted").
func (d *DB) RecoverSends(ctx context.Context, now time.Time) ([]QueuedSend, error) {
	return d.finishWhere(ctx, QueueSending, `1=1`, QueueFailed, "interrupted", now)
}

// FailAgentSends marks every pending send of an agent failed (the agent lost access).
func (d *DB) FailAgentSends(ctx context.Context, agentID, reason string, now time.Time) ([]QueuedSend, error) {
	return d.finishWhere(ctx, QueuePending, `q.agent_id=?`, QueueFailed, reason, now, agentID)
}
