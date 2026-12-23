package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
)

// AppVersionKey is the setting that names the version of Pigeonhole that last started with
// this data. An older build that cannot open the data reads it to say which version is needed,
// so the key and the settings table must stay readable by every later version.
const AppVersionKey = "app_version"

// NewerDataError means a newer version of Pigeonhole upgraded the data and this build cannot
// open it. Nothing was changed.
type NewerDataError struct {
	// AppVersion is the version that last used the data ("" if unknown).
	AppVersion string
	// Reason is the technical detail, for the log.
	Reason string
}

func (e *NewerDataError) Error() string {
	v := e.AppVersion
	if v == "" {
		v = "unknown"
	}
	return fmt.Sprintf("the data belongs to a newer version of Pigeonhole (%s): %s; refusing to open", v, e.Reason)
}

// SaveAppVersion records version as the one that last started with this data. Call it only once
// everything is open: a build that cannot open the data must not overwrite the newer version.
func (d *DB) SaveAppVersion(ctx context.Context, version string) error {
	return d.SetSetting(ctx, AppVersionKey, strings.TrimPrefix(version, "v"))
}

// readAppVersion returns the recorded version, or "" if there is none or it cannot be read.
func readAppVersion(ctx context.Context, q *sql.DB) string {
	var v string
	if err := q.QueryRowContext(ctx, `SELECT value FROM settings WHERE key=?`, AppVersionKey).Scan(&v); err != nil {
		return ""
	}
	return v
}

// NewerData describes data that this build cannot open although app.db itself is readable (the
// WhatsApp session database was upgraded).
func (d *DB) NewerData(ctx context.Context, reason string) *NewerDataError {
	return &NewerDataError{AppVersion: readAppVersion(ctx, d.R), Reason: reason}
}
