package store

import (
	"context"
	"database/sql"
	"errors"
)

// GetSetting returns the value for key; ok=false if unset.
func (d *DB) GetSetting(ctx context.Context, key string) (value string, ok bool, err error) {
	err = d.R.QueryRowContext(ctx, `SELECT value FROM settings WHERE key=?`, key).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return value, true, nil
}

// reservedRetentionKey gates audit deletion (see audit_no_delete trigger); only Retain may write it.
const reservedRetentionKey = "retention_running"

// SetSetting upserts key=value.
func (d *DB) SetSetting(ctx context.Context, key, value string) error {
	if key == reservedRetentionKey {
		return errors.New("store: setting " + reservedRetentionKey + " is reserved")
	}
	_, err := d.W.ExecContext(ctx, `INSERT INTO settings(key,value) VALUES (?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, key, value)
	return err
}

// PNForLID looks up the phone-number JID for a LID JID. ok=false if unknown.
func (d *DB) PNForLID(ctx context.Context, lid string) (pn string, ok bool, err error) {
	err = d.R.QueryRowContext(ctx, `SELECT pn FROM lid_map WHERE lid=?`, lid).Scan(&pn)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return pn, true, nil
}

// PutLIDMapping upserts lid -> pn.
func (d *DB) PutLIDMapping(ctx context.Context, lid, pn string) error {
	_, err := d.W.ExecContext(ctx, `INSERT INTO lid_map(lid,pn) VALUES (?,?) ON CONFLICT(lid) DO UPDATE SET pn=excluded.pn`, lid, pn)
	return err
}
