package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Project groups chats an agent may access.
type Project struct {
	ID        string
	Name      string
	Color     string
	Notes     string
	CreatedAt time.Time
	Archived  bool
}

// Member is an allow-listed chat (contact or group) of a project.
type Member struct {
	Kind        string // "contact" | "group"
	JID         string
	PN          string
	DisplayName string
	Username    string // WhatsApp username without "@" ("" if added by number)
	AddedAt     time.Time
}

// CreateProject creates a project.
func (d *DB) CreateProject(ctx context.Context, name, color string) (Project, error) {
	id, err := newID()
	if err != nil {
		return Project{}, err
	}
	now := time.Now()
	if _, err := d.W.ExecContext(ctx, `INSERT INTO projects(id,name,color,created_at) VALUES (?,?,?,?)`, id, name, color, ms(now)); err != nil {
		return Project{}, err
	}
	return Project{ID: id, Name: name, Color: color, CreatedAt: fromMS(ms(now))}, nil
}

// ArchiveProject archives a project (data is kept; membership stops counting).
func (d *DB) ArchiveProject(ctx context.Context, id string) error {
	res, err := d.W.ExecContext(ctx, `UPDATE projects SET archived=1 WHERE id=?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// ListProjects lists projects oldest first.
func (d *DB) ListProjects(ctx context.Context, includeArchived bool) ([]Project, error) {
	q := `SELECT id,name,color,notes,created_at,archived FROM projects`
	if !includeArchived {
		q += ` WHERE archived=0`
	}
	q += ` ORDER BY created_at, id`
	rows, err := d.R.QueryContext(ctx, q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Project
	for rows.Next() {
		var p Project
		var c int64
		var ar int
		if err := rows.Scan(&p.ID, &p.Name, &p.Color, &p.Notes, &c, &ar); err != nil {
			return nil, err
		}
		p.CreatedAt, p.Archived = fromMS(c), ar == 1
		out = append(out, p)
	}
	return out, rows.Err()
}

// AddMember adds (or updates the names of) a member. Kind must be contact|group.
func (d *DB) AddMember(ctx context.Context, projectID string, m Member) error {
	var pn any
	if m.PN != "" {
		pn = m.PN
	}
	_, err := d.W.ExecContext(ctx, `INSERT INTO members(project_id,kind,jid,pn,display_name,username,added_at) VALUES (?,?,?,?,?,?,?)
		ON CONFLICT(project_id,jid) DO UPDATE SET kind=excluded.kind, pn=COALESCE(excluded.pn, members.pn),
			display_name=CASE WHEN excluded.display_name='' THEN members.display_name ELSE excluded.display_name END,
			username=CASE WHEN excluded.username='' THEN members.username ELSE excluded.username END`,
		projectID, m.Kind, m.JID, pn, m.DisplayName, m.Username, ms(time.Now()))
	return err
}

// ListMembers lists a project's members, oldest first.
func (d *DB) ListMembers(ctx context.Context, projectID string) ([]Member, error) {
	rows, err := d.R.QueryContext(ctx, `SELECT kind,jid,COALESCE(pn,''),display_name,username,added_at FROM members WHERE project_id=? ORDER BY added_at, jid`, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Member
	for rows.Next() {
		var m Member
		var t int64
		if err := rows.Scan(&m.Kind, &m.JID, &m.PN, &m.DisplayName, &m.Username, &t); err != nil {
			return nil, err
		}
		m.AddedAt = fromMS(t)
		out = append(out, m)
	}
	return out, rows.Err()
}

// RemoveMember removes jid from the project. If the chat is then in no project at all
// (archived ones count: archiving is reversible, deletion is not), its messages and
// media files are deleted and orphaned=true. Files are removed after the DB commit.
// NOTE: (orphaned=true, err!=nil) means the DB rows are deleted but some file removal failed.
func (d *DB) RemoveMember(ctx context.Context, projectID, jid string) (orphaned bool, err error) {
	tx, err := d.W.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `DELETE FROM members WHERE project_id=? AND jid=?`, projectID, jid)
	if err != nil {
		return false, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return false, nil
	}
	orphaned, paths, dirs, err := purgeIfOrphaned(ctx, tx, jid)
	if err != nil {
		return false, err
	}
	if !orphaned {
		return false, tx.Commit()
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	return true, errors.Join(d.removeFiles(paths), d.removeDirs(dirs))
}

// PurgeOrphanedChat deletes jid's messages and media files if the chat is in no project
// (archived ones count). The control API calls it again after reloading the gate, so a
// message saved between RemoveMember and the reload does not stay behind.
func (d *DB) PurgeOrphanedChat(ctx context.Context, jid string) (bool, error) {
	tx, err := d.W.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	orphaned, paths, dirs, err := purgeIfOrphaned(ctx, tx, jid)
	if err != nil || !orphaned {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	return true, errors.Join(d.removeFiles(paths), d.removeDirs(dirs))
}

// purgeIfOrphaned deletes jid's messages inside tx if no project holds jid and returns the
// media files and keyframe dirs to remove after commit (transcript rows go with their
// messages). A chat still in a project is left alone (and the caller's tx is still to be
// committed).
func purgeIfOrphaned(ctx context.Context, tx *sql.Tx, jid string) (bool, []string, []string, error) {
	var left int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM members WHERE jid=?`, jid).Scan(&left); err != nil {
		return false, nil, nil, err
	}
	if left > 0 {
		return false, nil, nil, nil
	}
	paths, err := collectPaths(ctx, tx, `SELECT media_path FROM messages WHERE chat_jid=? AND media_path!=''`, jid)
	if err != nil {
		return false, nil, nil, err
	}
	dirs, err := collectPaths(ctx, tx, `SELECT keyframe_dir FROM transcripts WHERE chat_jid=? AND keyframe_dir!=''`, jid)
	if err != nil {
		return false, nil, nil, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM messages WHERE chat_jid=?`, jid); err != nil {
		return false, nil, nil, err
	}
	return true, paths, dirs, nil
}

// MembershipIndex maps jid -> sorted ids of non-archived projects containing it.
func (d *DB) MembershipIndex(ctx context.Context) (map[string][]string, error) {
	rows, err := d.R.QueryContext(ctx, `SELECT m.jid, m.project_id FROM members m JOIN projects p ON p.id=m.project_id WHERE p.archived=0`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]string{}
	for rows.Next() {
		var j, p string
		if err := rows.Scan(&j, &p); err != nil {
			return nil, err
		}
		out[j] = append(out[j], p)
	}
	for _, v := range out {
		sort.Strings(v)
	}
	return out, rows.Err()
}

type queryer interface {
	QueryContext(ctx context.Context, q string, args ...any) (*sql.Rows, error)
}

func collectPaths(ctx context.Context, q queryer, query string, args ...any) ([]string, error) {
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// removeFiles deletes files, but only inside d.mediaDir (Clean + prefix check; absolute paths
// only). Missing files are ignored; paths outside the media dir are skipped and reported.
func (d *DB) removeFiles(paths []string) error {
	root := filepath.Clean(d.mediaDir) + string(filepath.Separator)
	var errs []error
	for _, p := range paths {
		if p == "" {
			continue
		}
		c := filepath.Clean(p)
		if !filepath.IsAbs(c) || !strings.HasPrefix(c, root) {
			errs = append(errs, fmt.Errorf("refusing to delete media path outside media dir: %q", p))
			continue
		}
		if err := os.Remove(c); err != nil && !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}
