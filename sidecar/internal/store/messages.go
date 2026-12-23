package store

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/furkanmeclis/pigeonhole/sidecar/internal/model"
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
//   - type "revoke": ev.ID is the target message; sets revoked=1, clears text, caption and
//     raw media keys, and deletes its media file.
//
// Sender checks (a group member must not be able to rewrite someone else's message, which
// agents would then read as genuine): an edit or revoke is applied only if its sender is
// the target's stored sender (see sameSender), and a message whose (chat, id) is already
// held by another sender's message is not stored. Both return ErrIgnored. WhatsApp also
// lets group admins revoke other members' messages; admin status is not known here, so
// such revokes are ignored and the message stays stored until retention removes it.
//
// Edits and revokes never change the target row's sender. An edit/revoke whose target is
// unknown is stored as its own placeholder row; a later message with that id from another
// sender replaces the placeholder instead of being merged with it.
// Media.Raw is stored in raw_media_key; an upsert without Raw keeps the stored value.
func (d *DB) SaveMessage(ctx context.Context, ev model.Event) error {
	switch ev.Type {
	case "edit", "revoke":
		return d.saveMutation(ctx, ev)
	}
	tx, err := d.W.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	cur, found, err := storedSender(ctx, tx, ev.Chat, ev.ID)
	if err != nil {
		return err
	}
	if found {
		same, err := sameSender(ctx, tx, cur, ev)
		if err != nil {
			return err
		}
		if !same {
			if cur.Type != "edit" && cur.Type != "revoke" {
				return ErrIgnored
			}
			// A placeholder left by someone else's edit/revoke must not taint the message.
			if _, err := tx.ExecContext(ctx, `DELETE FROM messages WHERE chat_jid=? AND id=?`, ev.Chat, ev.ID); err != nil {
				return err
			}
		}
	}
	if err := d.upsertMessage(ctx, tx, ev); err != nil {
		return err
	}
	return tx.Commit()
}

type querier interface {
	QueryRowContext(ctx context.Context, q string, args ...any) *sql.Row
}

// senderRow is the identity of a stored message.
type senderRow struct {
	Sender string
	FromMe bool
	Type   string
}

func storedSender(ctx context.Context, q querier, chat, id string) (senderRow, bool, error) {
	var r senderRow
	var fm int
	err := q.QueryRowContext(ctx, `SELECT sender_jid, from_me, type FROM messages WHERE chat_jid=? AND id=?`, chat, id).
		Scan(&r.Sender, &fm, &r.Type)
	if errors.Is(err, sql.ErrNoRows) {
		return senderRow{}, false, nil
	}
	if err != nil {
		return senderRow{}, false, err
	}
	r.FromMe = fm == 1
	return r, true, nil
}

// sameSender reports whether ev comes from the sender of the stored row. Own messages
// match only own events (from_me on both sides: the account's own PN and LID both count,
// and other people can never produce from_me events). Otherwise the sender JIDs are
// compared after mapping a LID to its phone number through lid_map (the row and the event
// may have been stored before and after the mapping was learned). Empty senders never match.
func sameSender(ctx context.Context, q querier, row senderRow, ev model.Event) (bool, error) {
	if row.FromMe || ev.FromMe {
		return row.FromMe && ev.FromMe, nil
	}
	a, err := canonicalSender(ctx, q, row.Sender)
	if err != nil {
		return false, err
	}
	b, err := canonicalSender(ctx, q, ev.Sender)
	if err != nil {
		return false, err
	}
	return a != "" && a == b, nil
}

func canonicalSender(ctx context.Context, q querier, s string) (string, error) {
	if !strings.HasSuffix(s, "@lid") {
		return s, nil
	}
	var pn string
	err := q.QueryRowContext(ctx, `SELECT pn FROM lid_map WHERE lid=?`, s).Scan(&pn)
	if errors.Is(err, sql.ErrNoRows) {
		return s, nil
	}
	if err != nil {
		return "", err
	}
	return pn, nil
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
		reaction_target,reaction_emoji,edited,revoked,media_kind,media_mime,media_size,media_caption,media_path,raw_media_key,backfill)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(chat_jid,id) DO UPDATE SET
		  sender_jid=excluded.sender_jid, from_me=excluded.from_me, ts=excluded.ts, type=excluded.type,
		  text=CASE WHEN messages.revoked=1 THEN '' WHEN messages.edited=1 AND excluded.edited=0 THEN messages.text ELSE excluded.text END,
		  quoted_id=excluded.quoted_id, quoted_text=excluded.quoted_text, quoted_sender=excluded.quoted_sender,
		  reaction_target=excluded.reaction_target, reaction_emoji=excluded.reaction_emoji,
		  backfill=MIN(messages.backfill,excluded.backfill),
		  edited=MAX(messages.edited,excluded.edited), revoked=MAX(messages.revoked,excluded.revoked),
		  media_kind=excluded.media_kind, media_mime=excluded.media_mime, media_size=excluded.media_size,
		  media_caption=CASE WHEN messages.revoked=1 THEN '' WHEN messages.edited=1 AND excluded.edited=0 THEN messages.media_caption ELSE excluded.media_caption END,
		  media_path=CASE WHEN messages.revoked=1 THEN '' WHEN excluded.media_path!='' THEN excluded.media_path ELSE messages.media_path END,
		  raw_media_key=CASE WHEN messages.revoked=1 OR excluded.revoked=1 THEN NULL
		    WHEN excluded.raw_media_key IS NOT NULL THEN excluded.raw_media_key ELSE messages.raw_media_key END`,
		ev.ID, ev.Chat, ev.Sender, b2i(ev.FromMe), ms(ev.TS), ev.Type, ev.Text, q.ID, q.Text, q.Sender,
		r.TargetID, r.Emoji, b2i(ev.Edited), b2i(ev.Revoked), m.Kind, m.Mime, m.Size, m.Caption, m.Path, rawArg(m.Raw, ev.Revoked), b2i(ev.Backfill))
	return err
}

// rawArg maps empty raw media keys (and any on a revoked event) to SQL NULL.
func rawArg(raw []byte, revoked bool) any {
	if len(raw) == 0 || revoked {
		return nil
	}
	return raw
}

func (d *DB) saveMutation(ctx context.Context, ev model.Event) error {
	tx, err := d.W.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	cur, found, err := storedSender(ctx, tx, ev.Chat, ev.ID)
	if err != nil {
		return err
	}
	if !found {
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
	same, err := sameSender(ctx, tx, cur, ev)
	if err != nil {
		return err
	}
	if !same {
		return ErrIgnored
	}
	var files, dirs []string
	if ev.Type == "edit" {
		_, err = tx.ExecContext(ctx, `UPDATE messages SET text=?, edited=1,
			media_caption=CASE WHEN media_kind!='' THEN ? ELSE media_caption END
			WHERE chat_jid=? AND id=? AND revoked=0`, ev.Text, ev.Text, ev.Chat, ev.ID)
	} else {
		files, err = collectPaths(ctx, tx, `SELECT media_path FROM messages WHERE chat_jid=? AND id=? AND media_path!=''`, ev.Chat, ev.ID)
		if err != nil {
			return err
		}
		dirs, err = collectPaths(ctx, tx, `SELECT keyframe_dir FROM transcripts WHERE chat_jid=? AND id=? AND keyframe_dir!=''`, ev.Chat, ev.ID)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM transcripts WHERE chat_jid=? AND id=?`, ev.Chat, ev.ID); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE messages SET revoked=1, text='', media_caption='', media_path='', raw_media_key=NULL
			WHERE chat_jid=? AND id=?`, ev.Chat, ev.ID)
	}
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return errors.Join(d.removeFiles(files), d.removeDirs(dirs))
}

// History returns up to limit messages of chat strictly older than before (zero = no bound),
// the newest `limit` of them, in ascending time order. limit<=0 means 50 (max 1000).
func (d *DB) History(ctx context.Context, chat string, before time.Time, limit int) ([]model.Event, error) {
	return d.HistoryRange(ctx, chat, time.Time{}, before, limit)
}

// OldestMessage returns the chat's oldest stored message (false if none).
func (d *DB) OldestMessage(ctx context.Context, chat string) (model.Event, bool, error) {
	rows, err := d.R.QueryContext(ctx, `SELECT `+messageCols+` FROM messages WHERE chat_jid=? ORDER BY ts ASC, rowid ASC LIMIT 1`, chat)
	if err != nil {
		return model.Event{}, false, err
	}
	defer rows.Close()
	if !rows.Next() {
		return model.Event{}, false, rows.Err()
	}
	e, err := scanEvent(rows)
	return e, err == nil, err
}

// HistoryRange is History limited to messages at or after since (zero = no lower bound): the
// newest limit messages with since <= ts < before, oldest first.
func (d *DB) HistoryRange(ctx context.Context, chat string, since, before time.Time, limit int) ([]model.Event, error) {
	if limit <= 0 {
		limit = defaultHistoryLimit
	}
	if limit > maxHistoryLimit {
		limit = maxHistoryLimit
	}
	q := `SELECT ` + messageCols + ` FROM messages WHERE chat_jid=?`
	args := []any{chat}
	if !before.IsZero() {
		q += ` AND ts<?`
		args = append(args, ms(before))
	}
	if !since.IsZero() {
		q += ` AND ts>=?`
		args = append(args, ms(since))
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
		e, err := scanEvent(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	if err := d.attachTranscripts(ctx, out); err != nil {
		return nil, err
	}
	return out, nil
}

const messageCols = `id,chat_jid,sender_jid,from_me,ts,type,text,quoted_id,quoted_text,quoted_sender,reaction_target,reaction_emoji,
		edited,revoked,media_kind,media_mime,media_size,media_caption,media_path,raw_media_key`

type scanner interface{ Scan(dest ...any) error }

func scanEvent(s scanner) (model.Event, error) {
	var e model.Event
	var ts int64
	var fm, ed, rv int
	var qi, qt, qs, rt, re string
	var m model.Media
	if err := s.Scan(&e.ID, &e.Chat, &e.Sender, &fm, &ts, &e.Type, &e.Text, &qi, &qt, &qs, &rt, &re,
		&ed, &rv, &m.Kind, &m.Mime, &m.Size, &m.Caption, &m.Path, &m.Raw); err != nil {
		return model.Event{}, err
	}
	if len(m.Raw) == 0 {
		m.Raw = nil
	}
	e.FromMe, e.Edited, e.Revoked, e.TS = fm == 1, ed == 1, rv == 1, fromMS(ts)
	if m.Kind != "" || m.Caption != "" || m.Path != "" || m.Raw != nil {
		e.Media = &m
	}
	if qi != "" {
		e.Quoted = &model.Quoted{ID: qi, Text: qt, Sender: qs}
	}
	if e.Type == "reaction" || rt != "" {
		e.Reaction = &model.Reaction{TargetID: rt, Emoji: re}
	}
	return e, nil
}

// MessageInChat returns the stored message (chat, id). ErrNotFound if absent.
// SECURITY: callers MUST gate-check chat (and the agent's projects) first.
func (d *DB) MessageInChat(ctx context.Context, chat, id string) (model.Event, error) {
	row := d.R.QueryRowContext(ctx, `SELECT `+messageCols+` FROM messages WHERE chat_jid=? AND id=?`, chat, id)
	e, err := scanEvent(row)
	if errors.Is(err, sql.ErrNoRows) {
		return model.Event{}, ErrNotFound
	}
	if err != nil {
		return model.Event{}, err
	}
	evs := []model.Event{e}
	if err := d.attachTranscripts(ctx, evs); err != nil {
		return model.Event{}, err
	}
	return evs[0], nil
}

// maxSameID bounds MessagesByID: an id stored in more chats than this is reported as
// ambiguous anyway.
const maxSameID = 16

// MessagesByID returns the stored messages with id in any chat, newest first (message IDs
// are only unique per chat). An empty result is not an error.
// SECURITY: this is not scoped to any chat. Callers MUST gate-check each returned Chat
// (and the agent's projects) before exposing or acting on a message.
func (d *DB) MessagesByID(ctx context.Context, id string) ([]model.Event, error) {
	rows, err := d.R.QueryContext(ctx, `SELECT `+messageCols+` FROM messages WHERE id=? ORDER BY ts DESC, rowid DESC LIMIT ?`, id, maxSameID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.Event
	for rows.Next() {
		e, err := scanEvent(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := d.attachTranscripts(ctx, out); err != nil {
		return nil, err
	}
	return out, nil
}

// SetMediaPath records the local path of a downloaded media file for (chat, id).
// It returns ErrNotFound if the message is absent or revoked.
func (d *DB) SetMediaPath(ctx context.Context, chat, id, path string) error {
	res, err := d.W.ExecContext(ctx, `UPDATE messages SET media_path=? WHERE chat_jid=? AND id=? AND revoked=0`, path, chat, id)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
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
	dirs, err := collectPaths(ctx, tx, `SELECT t.keyframe_dir FROM transcripts t JOIN messages m ON m.chat_jid=t.chat_jid AND m.id=t.id
		WHERE m.ts<? AND t.keyframe_dir!=''`, msgCut)
	if err != nil {
		return err
	}
	// transcripts rows go with their messages (FOREIGN KEY ... ON DELETE CASCADE)
	if _, err := tx.ExecContext(ctx, `DELETE FROM messages WHERE ts<?`, msgCut); err != nil {
		return err
	}
	// Finished queued sends (no content left) go with the audit log they are recorded in.
	if _, err := tx.ExecContext(ctx, `DELETE FROM send_queue WHERE status NOT IN ('pending','sending') AND updated_at<?`, auditCut); err != nil {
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
	return errors.Join(d.removeFiles(files), d.removeDirs(dirs))
}

func chatPlaceholders(chats []string) (string, []any) {
	ph := strings.TrimSuffix(strings.Repeat("?,", len(chats)), ",")
	args := make([]any, len(chats))
	for i, c := range chats {
		args[i] = c
	}
	return ph, args
}

// MessageRowID returns the storage position (rowid) of message id within chats (the most
// recently stored one if several chats hold the id). ErrNotFound if it is not stored in any
// of chats. Rowids grow with every insert and an upsert keeps its row's rowid, so a rowid
// orders messages by when Pigeonhole stored them, whatever their WhatsApp timestamp.
// (The messages table is never VACUUMed in place; VACUUM INTO backups leave it untouched.)
func (d *DB) MessageRowID(ctx context.Context, id string, chats []string) (int64, error) {
	if len(chats) == 0 {
		return 0, ErrNotFound
	}
	ph, args := chatPlaceholders(chats)
	var row int64
	err := d.R.QueryRowContext(ctx, `SELECT rowid FROM messages WHERE id=? AND chat_jid IN (`+ph+`)
		ORDER BY rowid DESC LIMIT 1`, append([]any{id}, args...)...).Scan(&row)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNotFound
	}
	return row, err
}

// LatestStored returns the id and storage position of the message of chats stored last
// ("", 0 if none is stored).
func (d *DB) LatestStored(ctx context.Context, chats []string) (string, int64, error) {
	if len(chats) == 0 {
		return "", 0, nil
	}
	ph, args := chatPlaceholders(chats)
	return d.latestRow(ctx, `SELECT id, rowid FROM messages WHERE chat_jid IN (`+ph+`) ORDER BY rowid DESC LIMIT 1`, args)
}

// LatestStoredOf returns the id and storage position of the message stored last among those
// evs refer to ("", 0 if none of them is stored). An edit, revoke or transcript event counts
// as the message it is about.
func (d *DB) LatestStoredOf(ctx context.Context, evs []model.Event) (string, int64, error) {
	var vals []string
	var args []any
	for _, e := range evs {
		if e.ID != "" {
			vals = append(vals, "(?,?)")
			args = append(args, e.Chat, e.ID)
		}
	}
	if len(vals) == 0 {
		return "", 0, nil
	}
	return d.latestRow(ctx, `SELECT id, rowid FROM messages WHERE (chat_jid, id) IN (VALUES `+strings.Join(vals, ",")+`)
		ORDER BY rowid DESC LIMIT 1`, args)
}

func (d *DB) latestRow(ctx context.Context, q string, args []any) (id string, row int64, err error) {
	err = d.R.QueryRowContext(ctx, q, args...).Scan(&id, &row)
	if errors.Is(err, sql.ErrNoRows) {
		return "", 0, nil
	}
	return id, row, err
}

// MessagesAfterRow returns messages of chats stored after rowid row: the newest `limit` of
// them in storage order (oldest first). more reports that older ones were left out. Messages
// fetched from the phone on request (Backfill) are not included: they are older than row
// whatever their position, and must not take the place of new ones.
func (d *DB) MessagesAfterRow(ctx context.Context, chats []string, row int64, limit int) ([]model.Event, bool, error) {
	if len(chats) == 0 || limit <= 0 {
		return nil, false, nil
	}
	ph, args := chatPlaceholders(chats)
	return d.newestAscending(ctx, `SELECT `+messageCols+` FROM messages WHERE chat_jid IN (`+ph+`) AND rowid>? AND backfill=0
		ORDER BY rowid DESC LIMIT ?`, append(args, row, limit+1), limit)
}

// MessagesAfterTime returns messages of chats with a WhatsApp timestamp strictly after ts:
// the newest `limit` of them in time order (oldest first). more reports that older ones were
// left out.
func (d *DB) MessagesAfterTime(ctx context.Context, chats []string, ts time.Time, limit int) ([]model.Event, bool, error) {
	if len(chats) == 0 || limit <= 0 {
		return nil, false, nil
	}
	ph, args := chatPlaceholders(chats)
	return d.newestAscending(ctx, `SELECT `+messageCols+` FROM messages WHERE chat_jid IN (`+ph+`) AND ts>?
		ORDER BY ts DESC, rowid DESC LIMIT ?`, append(args, ms(ts), limit+1), limit)
}

// newestAscending runs q (newest first, limit+1 rows) and returns up to limit rows reversed.
func (d *DB) newestAscending(ctx context.Context, q string, args []any, limit int) ([]model.Event, bool, error) {
	rows, err := d.R.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	var out []model.Event
	for rows.Next() {
		e, err := scanEvent(rows)
		if err != nil {
			return nil, false, err
		}
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	more := len(out) > limit
	if more {
		out = out[:limit]
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	if err := d.attachTranscripts(ctx, out); err != nil {
		return nil, false, err
	}
	return out, more, nil
}

// MessageRetention is how long messages are kept (setting retention_messages_days, default 30).
func (d *DB) MessageRetention(ctx context.Context) time.Duration {
	return time.Duration(d.daysSetting(ctx, "retention_messages_days", defaultMsgDays)) * 24 * time.Hour
}
