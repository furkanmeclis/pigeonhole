package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/furkanmeclis/pigeonhole/sidecar/internal/model"
)

// TranscriptKey names a message whose transcript is still pending.
type TranscriptKey struct{ Chat, ID, Kind string }

// PutTranscriptPending inserts a pending transcript row for the stored, non-revoked message
// (chat, id). created is false when a row already exists (whatever its status).
// ErrNotFound if the message is absent or revoked.
func (d *DB) PutTranscriptPending(ctx context.Context, chat, id, kind string, now time.Time) (bool, error) {
	res, err := d.W.ExecContext(ctx, `INSERT INTO transcripts(chat_jid,id,kind,status,body,created_at,updated_at)
		SELECT chat_jid, id, ?, 'pending', '{}', ?, ? FROM messages WHERE chat_jid=? AND id=? AND revoked=0
		ON CONFLICT(chat_jid,id) DO NOTHING`, kind, ms(now), ms(now), chat, id)
	if err != nil {
		return false, err
	}
	if n, _ := res.RowsAffected(); n == 1 {
		return true, nil
	}
	var one int
	err = d.W.QueryRowContext(ctx, `SELECT 1 FROM transcripts WHERE chat_jid=? AND id=?`, chat, id).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, ErrNotFound
	}
	return false, err
}

// SetTranscriptPending puts the transcript of (chat, id) back to pending, creating the row if
// needed. ErrNotFound if the message is absent or revoked.
func (d *DB) SetTranscriptPending(ctx context.Context, chat, id, kind string, now time.Time) error {
	res, err := d.W.ExecContext(ctx, `INSERT INTO transcripts(chat_jid,id,kind,status,body,created_at,updated_at)
		SELECT chat_jid, id, ?, 'pending', '{}', ?, ? FROM messages WHERE chat_jid=? AND id=? AND revoked=0
		ON CONFLICT(chat_jid,id) DO UPDATE SET kind=excluded.kind, status='pending', body='{}', updated_at=excluded.updated_at`,
		kind, ms(now), ms(now), chat, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// FinishTranscript stores the final transcript t (status done, failed or cancelled) of
// (chat, id) together with its keyframe directory. If the message is gone or revoked nothing
// is stored, keyframeDir is removed (only if inside the media dir) and ErrNotFound returned.
func (d *DB) FinishTranscript(ctx context.Context, chat, id string, t model.Transcript, keyframeDir string, now time.Time) error {
	body, err := json.Marshal(t)
	if err != nil {
		return err
	}
	tx, err := d.W.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var revoked int
	err = tx.QueryRowContext(ctx, `SELECT revoked FROM messages WHERE chat_jid=? AND id=?`, chat, id).Scan(&revoked)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && revoked == 1) {
		tx.Rollback()
		return errors.Join(ErrNotFound, d.removeDirs([]string{keyframeDir}))
	}
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO transcripts(chat_jid,id,kind,status,body,keyframe_dir,created_at,updated_at)
		VALUES (?,?,'',?,?,?,?,?)
		ON CONFLICT(chat_jid,id) DO UPDATE SET status=excluded.status, body=excluded.body,
		  keyframe_dir=excluded.keyframe_dir, updated_at=excluded.updated_at`,
		chat, id, t.Status, string(body), keyframeDir, ms(now), ms(now)); err != nil {
		return err
	}
	return tx.Commit()
}

// Transcript returns the stored transcript of (chat, id). ok is false when there is none or
// it is still pending.
func (d *DB) Transcript(ctx context.Context, chat, id string) (model.Transcript, bool, error) {
	var status, body string
	err := d.R.QueryRowContext(ctx, `SELECT status, body FROM transcripts WHERE chat_jid=? AND id=?`, chat, id).Scan(&status, &body)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && status == "pending") {
		return model.Transcript{}, false, nil
	}
	if err != nil {
		return model.Transcript{}, false, err
	}
	t, err := decodeTranscript(status, body)
	return t, err == nil, err
}

// PendingTranscripts lists every transcript still pending, oldest first.
func (d *DB) PendingTranscripts(ctx context.Context) ([]TranscriptKey, error) {
	rows, err := d.R.QueryContext(ctx, `SELECT chat_jid, id, kind FROM transcripts WHERE status='pending' ORDER BY created_at, rowid`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TranscriptKey
	for rows.Next() {
		var k TranscriptKey
		if err := rows.Scan(&k.Chat, &k.ID, &k.Kind); err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

// DeleteTranscript deletes the transcript of (chat, id) and its keyframe directory (only if
// that directory is inside the media dir; others are left and reported).
func (d *DB) DeleteTranscript(ctx context.Context, chat, id string) error {
	tx, err := d.W.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	dirs, err := collectPaths(ctx, tx, `SELECT keyframe_dir FROM transcripts WHERE chat_jid=? AND id=? AND keyframe_dir!=''`, chat, id)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM transcripts WHERE chat_jid=? AND id=?`, chat, id); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return d.removeDirs(dirs)
}

func decodeTranscript(status, body string) (model.Transcript, error) {
	var t model.Transcript
	if err := json.Unmarshal([]byte(body), &t); err != nil {
		return model.Transcript{}, fmt.Errorf("transcript body: %w", err)
	}
	t.Status = status
	return t, nil
}

// attachTranscripts sets Transcript on events that have a finished (non-pending) transcript,
// with a single query for all of them.
func (d *DB) attachTranscripts(ctx context.Context, evs []model.Event) error {
	var idx []int
	for i := range evs {
		if evs[i].Media != nil && !evs[i].Revoked {
			idx = append(idx, i)
		}
	}
	if len(idx) == 0 {
		return nil
	}
	ph := strings.TrimSuffix(strings.Repeat("(?,?),", len(idx)), ",")
	args := make([]any, 0, 2*len(idx))
	pos := make(map[[2]string]int, len(idx))
	for _, i := range idx {
		args = append(args, evs[i].Chat, evs[i].ID)
		pos[[2]string{evs[i].Chat, evs[i].ID}] = i
	}
	rows, err := d.R.QueryContext(ctx, `SELECT chat_jid, id, status, body FROM transcripts
		WHERE (chat_jid,id) IN (VALUES `+ph+`) AND status!='pending'`, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var c, id, status, body string
		if err := rows.Scan(&c, &id, &status, &body); err != nil {
			return err
		}
		t, err := decodeTranscript(status, body)
		if err != nil {
			continue // a damaged row hides the transcript, never the message
		}
		if i, ok := pos[[2]string{c, id}]; ok {
			evs[i].Transcript = &t
		}
	}
	return rows.Err()
}

// removeDirs removes directory trees, but only strictly inside d.mediaDir (Clean + prefix
// check; absolute paths only). Missing ones are ignored; others are skipped and reported.
func (d *DB) removeDirs(dirs []string) error {
	root := filepath.Clean(d.mediaDir) + string(filepath.Separator)
	var errs []error
	for _, p := range dirs {
		if p == "" {
			continue
		}
		c := filepath.Clean(p)
		if !filepath.IsAbs(c) || !strings.HasPrefix(c, root) {
			errs = append(errs, fmt.Errorf("refusing to delete keyframe dir outside media dir: %q", p))
			continue
		}
		if err := os.RemoveAll(c); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// TranscriptState returns the transcript row of (chat, id): status is "none" when there is
// no row; t is filled for done, failed and cancelled; keyframeDir as stored.
func (d *DB) TranscriptState(ctx context.Context, chat, id string) (status string, t model.Transcript, keyframeDir string, err error) {
	var body string
	err = d.R.QueryRowContext(ctx, `SELECT status, body, keyframe_dir FROM transcripts WHERE chat_jid=? AND id=?`, chat, id).Scan(&status, &body, &keyframeDir)
	if errors.Is(err, sql.ErrNoRows) {
		return "none", model.Transcript{}, "", nil
	}
	if err != nil {
		return "", model.Transcript{}, "", err
	}
	if status == "pending" {
		return status, model.Transcript{}, keyframeDir, nil
	}
	t, err = decodeTranscript(status, body)
	return status, t, keyframeDir, err
}
