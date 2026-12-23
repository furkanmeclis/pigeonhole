package store

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"time"
)

// Sentinel errors.
var (
	ErrNotFound = errors.New("store: not found")
	ErrRevoked  = errors.New("store: agent revoked")
	// ErrIgnored is returned by SaveMessage when an event was deliberately not applied:
	// an edit or revoke from someone other than the target's sender, or a message whose
	// id is already held by another sender's message. Nothing was stored; callers must not
	// publish the event.
	ErrIgnored = errors.New("store: event ignored")
)

func newID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

func ms(t time.Time) int64 { return t.UnixMilli() }

func fromMS(v int64) time.Time { return time.UnixMilli(v) }
