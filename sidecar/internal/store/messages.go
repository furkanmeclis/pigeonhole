package store

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"time"

	"wagate/internal/model"
)

const (
	defaultHistoryLimit = 50
	maxHistoryLimit     = 1000
	defaultMsgDays      = 30
	defaultAuditDays    = 90
)

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// SaveMessage stores an event. Normal messages are upserted by (chat, id).
//
//   - type "reaction": stored as its own row (type=reaction, reaction_target/emoji).
//   - type "edit": ev.ID is the target message; updates its text and sets edited=1.
//   - type "revoke": ev.ID is the target message; sets revoked=1, clears text and
//     caption, and deletes its media file.
//
// An edit/revoke whose target is unknown is stored as its own row.
func (d *DB) SaveMessage(ctx context.Context, ev model.Event) error {
	switch ev.Type {
	case "edit", "revoke":
		return d.saveMutation(ctx, ev)
	}
	return d.upsertMessage(ctx, d.W, ev)
}

type execer interface {
	ExecContext(ctx context.Context, q string, args ...any) (sql.Result, error)
}

func (d *DB) upsertMessage(ctx context.Context, x execer, ev model.Event) error {
	var m model.Media
	if ev.Media != nil {
		m = *ev.Media
	}
	var q model.Quoted
	if ev.Quoted != nil {
		q = *ev.Quoted
	}
	var r model.Reaction
	if ev.Reaction != nil {
		r = *ev.Reaction
	}
	_, err := x.ExecContext(ctx, `INSERT INTO messages(id,chat_jid,sender_jid,from_me,ts,type,text,quoted_id,quoted_text,quoted_sender,
		reaction_target,reaction_emoji,edited,revoked,media_kind,media_mime,media_size,media_caption,media_path)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(chat_jid,id) DO UPDATE SET
		  sender_jid=excluded.sender_jid, from_me=excluded.from_me, ts=excluded.ts, type=excluded.type,
		  text=CASE WHEN messages.revoked=1 THEN '' WHEN messages.edited=1 AND excluded.edited=0 THEN messages.text ELSE excluded.text END,
		  quoted_id=excluded.quoted_id, quoted_text=excluded.quoted_text, quoted_sender=excluded.quoted_sender,
		  reaction_target=excluded.reaction_target, reaction_emoji=excluded.reaction_emoji,
		  edited=MAX(messages.edited,excluded.edited), revoked=MAX(messages.revoked,excluded.revoked),
		  media_kind=excluded.media_kind, media_mime=excluded.media_mime, media_size=excluded.media_size,
		  media_caption=CASE WHEN messages.revoked=1 THEN '' WHEN messages.edited=1 AND excluded.edited=0 THEN messages.media_caption ELSE excluded.media_caption END,
		  media_path=CASE WHEN messages.revoked=1 THEN '' WHEN excluded.media_path!='' THEN excluded.media_path ELSE messages.media_path END`,
		ev.ID, ev.Chat, ev.Sender, b2i(ev.FromMe), ms(ev.TS), ev.Type, ev.Text, q.ID, q.Text, q.Sender,
		r.TargetID, r.Emoji, b2i(ev.Edited), b2i(ev.Revoked), m.Kind, m.Mime, m.Size, m.Caption, m.Path)
	return err
}

func (d *DB) saveMutation(ctx context.Context, ev model.Event) error {
	tx, err := d.W.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var exists int
	err = tx.QueryRowContext(ctx, `SELECT 1 FROM messages WHERE chat_jid=? AND id=?`, ev.Chat, ev.ID).Scan(&exists)
	if errors.Is(err, sql.ErrNoRows) {
		if ev.Type == "revoke" {
			ev.Revoked, ev.Text = true, ""
		} else {
			ev.Edited = true
		}
		if err := d.upsertMessage(ctx, tx, ev); err != nil {
			return err
		}
		return tx.Commit()
	}
	if err != nil {
		return err
	}
	var files []string
	if ev.Type == "edit" {
		_, err = tx.ExecContext(ctx, `UPDATE messages SET text=?, edited=1,
			media_caption=CASE WHEN media_kind!='' THEN ? ELSE media_caption END
			WHERE chat_jid=? AND id=? AND revoked=0`, ev.Text, ev.Text, ev.Chat, ev.ID)
	} else {
		files, err = collectPaths(ctx, tx, `SELECT media_path FROM messages WHERE chat_jid=? AND id=? AND media_path!=''`, ev.Chat, ev.ID)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE messages SET revoked=1, text='', media_caption='', media_path=''
			WHERE chat_jid=? AND id=?`, ev.Chat, ev.ID)
	}
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return d.removeFiles(files)
}

// History returns up to limit messages of chat strictly older than before (zero = no bound),
// the newest `limit` of them, in ascending time order. limit<=0 means 50 (max 1000).
func (d *DB) History(ctx context.Context, chat string, before time.Time, limit int) ([]model.Event, error) {
	if limit <= 0 {
		limit = defaultHistoryLimit
	}
	if limit > maxHistoryLimit {
		limit = maxHistoryLimit
	}
	q := `SELECT id,chat_jid,sender_jid,from_me,ts,type,text,quoted_id,quoted_text,quoted_sender,reaction_target,reaction_emoji,
		edited,revoked,media_kind,media_mime,media_size,media_caption,media_path FROM messages WHERE chat_jid=?`
	args := []any{chat}
	if !before.IsZero() {
		q += ` AND ts<?`
		args = append(args, ms(before))
	}
	q += ` ORDER BY ts DESC, rowid DESC LIMIT ?`
	args = append(args, limit)
	rows, err := d.R.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.Event
	for rows.Next() {
		var e model.Event
		var ts int64
		var fm, ed, rv int
		var qi, qt, qs, rt, re string
		var m model.Media
		if err := rows.Scan(&e.ID, &e.Chat, &e.Sender, &fm, &ts, &e.Type, &e.Text, &qi, &qt, &qs, &rt, &re,
			&ed, &rv, &m.Kind, &m.Mime, &m.Size, &m.Caption, &m.Path); err != nil {
			return nil, err
		}
		e.FromMe, e.Edited, e.Revoked, e.TS = fm == 1, ed == 1, rv == 1, fromMS(ts)
		if m.Kind != "" || m.Caption != "" || m.Path != "" {
			mm := m
			e.Media = &mm
		}
		if qi != "" {
			e.Quoted = &model.Quoted{ID: qi, Text: qt, Sender: qs}
		}
		if e.Type == "reaction" || rt != "" {
			e.Reaction = &model.Reaction{TargetID: rt, Emoji: re}
		}
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out, nil
}

func (d *DB) daysSetting(ctx context.Context, key string, def int) int {
	v, ok, err := d.GetSetting(ctx, key)
	if err != nil || !ok {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil || n <= 0 || n > 36500 {
		return def
	}
	return n
}

// Retain deletes messages (and their media files) older than retention_messages_days
// (default 30) and audit entries older than retention_audit_days (default 90).
// The audit delete runs with settings.retention_running='1' inside the same transaction,
// and the flag is reset to '0' before commit.
func (d *DB) Retain(ctx context.Context, now time.Time) error {
	msgDays := d.daysSetting(ctx, "retention_messages_days", defaultMsgDays)
	auditDays := d.daysSetting(ctx, "retention_audit_days", defaultAuditDays)
	msgCut := ms(now.Add(-time.Duration(msgDays) * 24 * time.Hour))
	auditCut := ms(now.Add(-time.Duration(auditDays) * 24 * time.Hour))

	tx, err := d.W.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	files, err := collectPaths(ctx, tx, `SELECT media_path FROM messages WHERE ts<? AND media_path!=''`, msgCut)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM messages WHERE ts<?`, msgCut); err != nil {
		return err
	}
	const setFlag = `INSERT INTO settings(key,value) VALUES ('retention_running',?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`
	if _, err := tx.ExecContext(ctx, setFlag, "1"); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM audit WHERE ts<?`, auditCut); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, setFlag, "0"); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return d.removeFiles(files)
}
