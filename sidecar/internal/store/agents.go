package store

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"time"
)

// Agent is an MCP client identity.
type Agent struct {
	ID         string
	Name       string
	CanWrite   bool
	CreatedAt  time.Time
	RevokedAt  *time.Time
	ProjectIDs []string
}

func hashToken(tok string) string {
	h := sha256.Sum256([]byte(tok))
	return hex.EncodeToString(h[:])
}

// CreateAgent creates an agent bound to projectIDs and returns the plain token
// (shown once; only its SHA-256 is stored).
func (d *DB) CreateAgent(ctx context.Context, name string, canWrite bool, projectIDs []string) (Agent, string, error) {
	id, err := newID()
	if err != nil {
		return Agent{}, "", err
	}
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return Agent{}, "", err
	}
	tok := "wag_" + base64.RawURLEncoding.EncodeToString(raw[:])
	now := time.Now()
	tx, err := d.W.BeginTx(ctx, nil)
	if err != nil {
		return Agent{}, "", err
	}
	defer tx.Rollback()
	cw := 0
	if canWrite {
		cw = 1
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO agents(id,name,token_hash,can_write,created_at) VALUES (?,?,?,?,?)`,
		id, name, hashToken(tok), cw, ms(now)); err != nil {
		return Agent{}, "", err
	}
	seen := map[string]bool{}
	var pids []string
	for _, p := range projectIDs {
		if seen[p] {
			continue
		}
		seen[p] = true
		if _, err := tx.ExecContext(ctx, `INSERT INTO agent_projects(agent_id,project_id) VALUES (?,?)`, id, p); err != nil {
			return Agent{}, "", err
		}
		pids = append(pids, p)
	}
	if err := tx.Commit(); err != nil {
		return Agent{}, "", err
	}
	return Agent{ID: id, Name: name, CanWrite: canWrite, CreatedAt: fromMS(ms(now)), ProjectIDs: pids}, tok, nil
}

// AgentByToken resolves a plain token. ErrNotFound if unknown, ErrRevoked if revoked.
func (d *DB) AgentByToken(ctx context.Context, token string) (Agent, error) {
	var a Agent
	var cw int
	var created int64
	var revoked sql.NullInt64
	err := d.R.QueryRowContext(ctx, `SELECT id,name,can_write,created_at,revoked_at FROM agents WHERE token_hash=?`, hashToken(token)).
		Scan(&a.ID, &a.Name, &cw, &created, &revoked)
	if errors.Is(err, sql.ErrNoRows) {
		return Agent{}, ErrNotFound
	}
	if err != nil {
		return Agent{}, err
	}
	a.CanWrite = cw == 1
	a.CreatedAt = fromMS(created)
	if revoked.Valid {
		t := fromMS(revoked.Int64)
		a.RevokedAt = &t
		return a, ErrRevoked
	}
	rows, err := d.R.QueryContext(ctx, `SELECT project_id FROM agent_projects WHERE agent_id=? ORDER BY project_id`, a.ID)
	if err != nil {
		return Agent{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return Agent{}, err
		}
		a.ProjectIDs = append(a.ProjectIDs, p)
	}
	return a, rows.Err()
}

// RevokeAgent marks the agent revoked (idempotent). ErrNotFound if no such agent.
func (d *DB) RevokeAgent(ctx context.Context, id string) error {
	res, err := d.W.ExecContext(ctx, `UPDATE agents SET revoked_at=COALESCE(revoked_at,?) WHERE id=?`, ms(time.Now()), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}
