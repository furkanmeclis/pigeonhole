package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"testing/fstest"
)

func openTemp(t *testing.T) (*DB, string) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "Pigeonhole") // space on purpose
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "app.db")
	db, err := Open(context.Background(), p)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db, p
}

func TestOpen_PragmasAndMigrate(t *testing.T) {
	db, p := openTemp(t)
	var s string
	if err := db.W.QueryRow(`PRAGMA journal_mode`).Scan(&s); err != nil || s != "wal" {
		t.Fatalf("journal_mode=%q err=%v", s, err)
	}
	var n int
	if err := db.W.QueryRow(`PRAGMA foreign_keys`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("foreign_keys=%d err=%v", n, err)
	}
	if err := db.R.QueryRow(`PRAGMA foreign_keys`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("reader foreign_keys=%d err=%v", n, err)
	}
	if err := db.W.QueryRow(`SELECT version FROM schema_version`).Scan(&n); err != nil || n != latestMigration(t) {
		t.Fatalf("schema_version=%d err=%v", n, err)
	}
	for _, f := range []string{p, p + "-wal", p + "-shm"} {
		fi, err := os.Stat(f)
		if err != nil {
			continue // wal/shm may not exist
		}
		if runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
			t.Fatalf("%s mode=%v", f, fi.Mode().Perm())
		}
	}
	if fi, err := os.Stat(p); err != nil || (runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600) {
		t.Fatalf("db mode err=%v", err)
	}
}

func TestOpen_BackupBeforeMigrate(t *testing.T) {
	db, p := openTemp(t)
	db.Close()
	bdir := filepath.Join(filepath.Dir(p), "backups")
	if es, _ := os.ReadDir(bdir); len(es) != 0 {
		t.Fatalf("fresh DB must not create backup, got %d", len(es))
	}
	// reopen with no pending migration: still no backup
	db, err := Open(context.Background(), p)
	if err != nil {
		t.Fatal(err)
	}
	db.Close()
	if es, _ := os.ReadDir(bdir); len(es) != 0 {
		t.Fatalf("no pending migration must not backup, got %d", len(es))
	}

	old := migrationFS
	latest := latestMigration(t)
	fake := fstest.MapFS{}
	ents, _ := fs.ReadDir(old, "migrations")
	for _, e := range ents {
		fake["migrations/"+e.Name()] = &fstest.MapFile{Data: mustRead(t, old, "migrations/"+e.Name())}
	}
	fake[fmt.Sprintf("migrations/%03d_fake.sql", latest+1)] = &fstest.MapFile{Data: []byte(`CREATE TABLE fake(x INTEGER);`)}
	migrationFS = fake
	t.Cleanup(func() { migrationFS = old })
	db, err = Open(context.Background(), p)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	es, _ := os.ReadDir(bdir)
	if len(es) != 1 {
		t.Fatalf("want 1 backup, got %d", len(es))
	}
	var v int
	if err := db.W.QueryRow(`SELECT version FROM schema_version`).Scan(&v); err != nil || v != latest+1 {
		t.Fatalf("version=%d err=%v", v, err)
	}
}

func TestAudit_AppendOnly(t *testing.T) {
	db, _ := openTemp(t)
	if _, err := db.W.Exec(`INSERT INTO audit(ts,actor,action,target,result,detail) VALUES (1,'a','x','t','ok','')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.W.Exec(`UPDATE audit SET actor='b'`); err == nil {
		t.Fatal("UPDATE must fail")
	}
	if _, err := db.W.Exec(`DELETE FROM audit`); err == nil {
		t.Fatal("DELETE must fail (no settings row)")
	}
	if _, err := db.W.Exec(`INSERT INTO settings(key,value) VALUES ('retention_running','0')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.W.Exec(`DELETE FROM audit`); err == nil {
		t.Fatal("DELETE must fail when flag=0")
	}
	if _, err := db.W.Exec(`UPDATE settings SET value='1' WHERE key='retention_running'`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.W.Exec(`DELETE FROM audit`); err != nil {
		t.Fatalf("DELETE must pass during retention: %v", err)
	}
}

func mustRead(t *testing.T, fsys fs.FS, name string) []byte {
	t.Helper()
	b, err := fs.ReadFile(fsys, name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestOpen_DowngradeRejected(t *testing.T) {
	db, p := openTemp(t)
	if _, err := db.W.Exec(`UPDATE schema_version SET version=99`); err != nil {
		t.Fatal(err)
	}
	reject := func(wantVersion string) {
		t.Helper()
		d, err := Open(context.Background(), p)
		if err == nil {
			d.Close()
			t.Fatal("Open must reject schema newer than binary")
		}
		var newer *NewerDataError
		if !errors.As(err, &newer) || newer.AppVersion != wantVersion {
			t.Fatalf("want NewerDataError with version %q, got %v", wantVersion, err)
		}
	}
	db.Close()
	reject("") // data from a version that did not record itself

	raw, err := sql.Open("sqlite", dsn(p, false))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`INSERT INTO settings(key,value) VALUES ('app_version','0.0.9')`); err != nil {
		t.Fatal(err)
	}
	raw.Close()
	reject("0.0.9")
	if es, _ := os.ReadDir(filepath.Join(filepath.Dir(p), "backups")); len(es) != 0 {
		t.Fatal("a rejected database must not be touched or backed up")
	}
}

func TestSaveAppVersion(t *testing.T) {
	db, _ := openTemp(t)
	for _, v := range []string{"v0.0.2", "0.0.9"} {
		if err := db.SaveAppVersion(ctx, v); err != nil {
			t.Fatal(err)
		}
	}
	if v, ok, err := db.GetSetting(ctx, AppVersionKey); v != "0.0.9" || !ok || err != nil {
		t.Fatalf("%q %v %v", v, ok, err)
	}
	if e := db.NewerData(ctx, "x"); e.AppVersion != "0.0.9" {
		t.Fatalf("%+v", e)
	}
}

func TestAudit_InsertOrReplaceBlocked(t *testing.T) {
	db, _ := openTemp(t)
	if _, err := db.W.Exec(`INSERT INTO audit(id,ts,actor,action) VALUES (1,1,'a','x')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.W.Exec(`INSERT OR REPLACE INTO audit(id,ts,actor,action) VALUES (1,2,'evil','y')`); err == nil {
		t.Fatal("INSERT OR REPLACE over existing audit row must fail")
	}
	var actor string
	if err := db.W.QueryRow(`SELECT actor FROM audit WHERE id=1`).Scan(&actor); err != nil || actor != "a" {
		t.Fatalf("row tampered: %q %v", actor, err)
	}
	if _, err := db.W.Exec(`INSERT INTO audit(ts,actor,action) VALUES (3,'b','z')`); err != nil {
		t.Fatalf("normal insert must still work: %v", err)
	}
}

func latestMigration(t *testing.T) int {
	t.Helper()
	ms, err := loadMigrations()
	if err != nil || len(ms) == 0 {
		t.Fatal(err)
	}
	return ms[len(ms)-1].version
}
