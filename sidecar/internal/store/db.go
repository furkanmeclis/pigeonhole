// Package store owns the app.db SQLite database.
package store

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite"
)

//go:embed migrations/*.sql
var embeddedMigrations embed.FS

// migrationFS is the migration source; tests swap it to inject extra migrations.
// Tests that swap it must not use t.Parallel (it is a package-level variable).
var migrationFS fs.FS = embeddedMigrations

// DB holds a single-connection writer pool and a separate reader pool.
type DB struct {
	W *sql.DB
	R *sql.DB

	// mediaDir is <dir of app.db>/media; media files outside it are never deleted.
	mediaDir string

	hookMu     sync.Mutex
	auditHooks []func(Entry)
}

// Close closes both pools.
func (d *DB) Close() error {
	return errors.Join(d.W.Close(), d.R.Close())
}

const basePragmas = "_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_pragma=synchronous(NORMAL)"

// FileURI is path as an SQLite file: URI. Windows paths become file:///C:/dir/app.db, the
// form SQLite expects there; a bare C:\dir would be read as a URI authority.
func FileURI(path string) string {
	p := filepath.ToSlash(path)
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	u := url.URL{Scheme: "file", Path: p}
	return u.String()
}

func dsn(path string, readOnly bool) string {
	q := basePragmas
	if readOnly {
		q += "&_pragma=query_only(1)"
	}
	return FileURI(path) + "?" + q
}

// Open opens (creating if needed) app.db at path, applies pragmas and migrations.
func Open(ctx context.Context, path string) (*DB, error) {
	// Create the file 0600 up front so it is never briefly world-readable.
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	f.Close()

	w, err := sql.Open("sqlite", dsn(path, false))
	if err != nil {
		return nil, err
	}
	w.SetMaxOpenConns(1)
	if err := w.PingContext(ctx); err != nil {
		w.Close()
		return nil, err
	}
	if err := migrate(ctx, w, path); err != nil {
		w.Close()
		return nil, fmt.Errorf("migrate: %w", err)
	}
	r, err := sql.Open("sqlite", dsn(path, true))
	if err != nil {
		w.Close()
		return nil, err
	}
	if err := r.PingContext(ctx); err != nil {
		w.Close()
		r.Close()
		return nil, err
	}
	d := &DB{W: w, R: r, mediaDir: filepath.Join(filepath.Dir(path), "media")}
	chmodDB(path)
	return d, nil
}

func chmodDB(path string) {
	for _, f := range []string{path, path + "-wal", path + "-shm"} {
		if _, err := os.Stat(f); err == nil {
			_ = os.Chmod(f, 0o600)
		}
	}
}

type migration struct {
	version int
	name    string
	sql     string
}

func loadMigrations() ([]migration, error) {
	ents, err := fs.ReadDir(migrationFS, "migrations")
	if err != nil {
		return nil, err
	}
	var ms []migration
	for _, e := range ents {
		n := e.Name()
		if e.IsDir() || !strings.HasSuffix(n, ".sql") {
			continue
		}
		num, _, ok := strings.Cut(n, "_")
		v, err := strconv.Atoi(num)
		if !ok || err != nil {
			return nil, fmt.Errorf("bad migration name %q", n)
		}
		b, err := fs.ReadFile(migrationFS, "migrations/"+n)
		if err != nil {
			return nil, err
		}
		ms = append(ms, migration{v, n, string(b)})
	}
	sort.Slice(ms, func(i, j int) bool { return ms[i].version < ms[j].version })
	return ms, nil
}

func currentVersion(ctx context.Context, w *sql.DB) (int, error) {
	var n int
	err := w.QueryRowContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='schema_version'`).Scan(&n)
	if err != nil || n == 0 {
		return 0, err
	}
	var v sql.NullInt64
	if err := w.QueryRowContext(ctx, `SELECT MAX(version) FROM schema_version`).Scan(&v); err != nil {
		return 0, err
	}
	return int(v.Int64), nil
}

func migrate(ctx context.Context, w *sql.DB, path string) error {
	ms, err := loadMigrations()
	if err != nil {
		return err
	}
	cur, err := currentVersion(ctx, w)
	if err != nil {
		return err
	}
	if len(ms) > 0 && cur > ms[len(ms)-1].version {
		return &NewerDataError{
			AppVersion: readAppVersion(ctx, w),
			Reason:     fmt.Sprintf("database schema version %d, this build supports %d", cur, ms[len(ms)-1].version),
		}
	}
	var pending []migration
	for _, m := range ms {
		if m.version > cur {
			pending = append(pending, m)
		}
	}
	if len(pending) == 0 {
		return nil
	}
	if cur >= 1 {
		if err := backup(ctx, w, filepath.Join(filepath.Dir(path), "backups")); err != nil {
			return fmt.Errorf("backup: %w", err)
		}
	}
	for _, m := range pending {
		tx, err := w.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, m.sql); err != nil {
			tx.Rollback()
			return fmt.Errorf("%s: %w", m.name, err)
		}
		if _, err := tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_version (version INTEGER NOT NULL)`); err != nil {
			tx.Rollback()
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM schema_version`); err != nil {
			tx.Rollback()
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO schema_version(version) VALUES (?)`, m.version); err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

func backup(ctx context.Context, w *sql.DB, dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	base := "app-" + time.Now().UTC().Format("20060102T150405Z")
	dst := filepath.Join(dir, base+".db")
	for i := 1; ; i++ {
		if _, err := os.Stat(dst); errors.Is(err, fs.ErrNotExist) {
			break
		}
		dst = filepath.Join(dir, fmt.Sprintf("%s-%d.db", base, i))
	}
	if _, err := w.ExecContext(ctx, `VACUUM INTO ?`, dst); err != nil {
		return err
	}
	return os.Chmod(dst, 0o600)
}
