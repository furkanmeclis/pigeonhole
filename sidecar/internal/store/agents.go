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

// How an agent was connected.
const (
	AuthToken  = "token"  // manual token, shown once
	AuthOAuth  = "oauth"  // OAuth authorization code + PKCE, approved in the UI
	AuthDevice = "device" // device flow from the stdio bridge, approved in the UI
)

// Agent is an MCP client identity.
type Agent struct {
	ID         string
	Name       string
	CanWrite   bool
	CreatedAt  time.Time
	RevokedAt  *time.Time
	ProjectIDs []string
	// Auth is AuthToken, AuthOAuth or AuthDevice.
	Auth string
	// Client is the name the client reported when it asked to connect (untrusted text).
	Client string
	// ExpiresAt is when the agent's access ends (nil = no limit). Once it passes the agent is
	// treated as revoked, even before ExpireAgents marks it.
	ExpiresAt *time.Time
}

// Expired reports whether the agent's time limit has passed at now.
func (a Agent) Expired(now time.Time) bool { return a.ExpiresAt != nil && !now.Before(*a.ExpiresAt) }

func hashToken(tok string) string {
	h := sha256.Sum256([]byte(tok))
	return hex.EncodeToString(h[:])
}

// newSecret returns prefix + 32 random bytes in base64url.
func newSecret(prefix string) (string, error) {
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return prefix + base64.RawURLEncoding.EncodeToString(raw[:]), nil
}

// CreateAgent creates an agent bound to projectIDs and returns the plain token
// (shown once; only its SHA-256 is stored).
func (d *DB) CreateAgent(ctx context.Context, name string, canWrite bool, projectIDs []string) (Agent, string, error) {
	tok, err := newSecret("wag_")
	if err != nil {
		return Agent{}, "", err
	}
	ag, err := d.insertAgent(ctx, name, canWrite, projectIDs, hashToken(tok), AuthToken, "")
	if err != nil {
		return Agent{}, "", err
	}
	return ag, tok, nil
}

// CreateLinkedAgent creates an agent connected by approval (auth AuthOAuth or AuthDevice). It
// has no usable manual token: its token_hash is the hash of a secret that is never revealed.
// It authenticates with tokens from IssueTokens.
func (d *DB) CreateLinkedAgent(ctx context.Context, name string, canWrite bool, projectIDs []string, auth, client string) (Agent, error) {
	if auth != AuthOAuth && auth != AuthDevice {
		return Agent{}, errors.New("store: linked agent needs auth oauth or device")
	}
	unused, err := newSecret("x_")
	if err != nil {
		return Agent{}, err
	}
	return d.insertAgent(ctx, name, canWrite, projectIDs, hashToken(unused), auth, client)
}

func (d *DB) insertAgent(ctx context.Context, name string, canWrite bool, projectIDs []string, tokenHash, auth, client string) (Agent, error) {
	id, err := newID()
	if err != nil {
		return Agent{}, err
	}
	now := time.Now()
	tx, err := d.W.BeginTx(ctx, nil)
	if err != nil {
		return Agent{}, err
	}
	defer tx.Rollback()
	cw := 0
	if canWrite {
		cw = 1
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO agents(id,name,token_hash,can_write,created_at,auth,client) VALUES (?,?,?,?,?,?,?)`,
		id, name, tokenHash, cw, ms(now), auth, client); err != nil {
		return Agent{}, err
	}
	seen := map[string]bool{}
	var pids []string
	for _, p := range projectIDs {
		if seen[p] {
			continue
		}
		seen[p] = true
		if _, err := tx.ExecContext(ctx, `INSERT INTO agent_projects(agent_id,project_id) VALUES (?,?)`, id, p); err != nil {
			return Agent{}, err
		}
		pids = append(pids, p)
	}
	if err := tx.Commit(); err != nil {
		return Agent{}, err
	}
	return Agent{ID: id, Name: name, CanWrite: canWrite, CreatedAt: fromMS(ms(now)), ProjectIDs: pids, Auth: auth, Client: client}, nil
}

const agentCols = `id,name,can_write,created_at,revoked_at,auth,client,expires_at`

type rowScanner interface{ Scan(dest ...any) error }

func scanAgent(r rowScanner) (Agent, error) {
	var a Agent
	var cw int
	var created int64
	var revoked, expires sql.NullInt64
	if err := r.Scan(&a.ID, &a.Name, &cw, &created, &revoked, &a.Auth, &a.Client, &expires); err != nil {
		return Agent{}, err
	}
	if expires.Valid {
		t := fromMS(expires.Int64)
		a.ExpiresAt = &t
	}
	a.CanWrite = cw == 1
	a.CreatedAt = fromMS(created)
	if revoked.Valid {
		t := fromMS(revoked.Int64)
		a.RevokedAt = &t
	}
	return a, nil
}

// AgentByToken resolves a plain token: a manual agent token or an unexpired OAuth access
// token. ErrNotFound if unknown or expired, ErrRevoked if the agent is revoked.
func (d *DB) AgentByToken(ctx context.Context, token string) (Agent, error) {
	h := hashToken(token)
	a, err := scanAgent(d.R.QueryRowContext(ctx, `SELECT `+agentCols+` FROM agents WHERE token_hash=?`, h))
	if errors.Is(err, sql.ErrNoRows) {
		var agentID string
		err = d.R.QueryRowContext(ctx, `SELECT agent_id FROM oauth_tokens WHERE hash=? AND kind='access' AND expires_at>?`, h, ms(time.Now())).Scan(&agentID)
		if errors.Is(err, sql.ErrNoRows) {
			return Agent{}, ErrNotFound
		}
		if err != nil {
			return Agent{}, err
		}
		return d.agentByID(ctx, agentID)
	}
	if err != nil {
		return Agent{}, err
	}
	return d.withProjects(ctx, a)
}

// AgentByID loads an agent with its projects. ErrNotFound if unknown, ErrRevoked if revoked.
func (d *DB) AgentByID(ctx context.Context, id string) (Agent, error) { return d.agentByID(ctx, id) }

func (d *DB) agentByID(ctx context.Context, id string) (Agent, error) {
	a, err := scanAgent(d.R.QueryRowContext(ctx, `SELECT `+agentCols+` FROM agents WHERE id=?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Agent{}, ErrNotFound
	}
	if err != nil {
		return Agent{}, err
	}
	return d.withProjects(ctx, a)
}

func (d *DB) withProjects(ctx context.Context, a Agent) (Agent, error) {
	if a.RevokedAt != nil || a.Expired(time.Now()) {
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

// RevokeAgent marks the agent revoked (idempotent) and deletes its OAuth access and refresh
// tokens. ErrNotFound if no such agent.
func (d *DB) RevokeAgent(ctx context.Context, id string) error {
	tx, err := d.W.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `UPDATE agents SET revoked_at=COALESCE(revoked_at,?) WHERE id=?`, ms(time.Now()), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM oauth_tokens WHERE agent_id=?`, id); err != nil {
		return err
	}
	return tx.Commit()
}

// SetAgentExpiry sets (or with nil removes) an agent's time limit. ErrNotFound if there is no
// such agent or it is already revoked (an expired agent stays revoked).
func (d *DB) SetAgentExpiry(ctx context.Context, id string, at *time.Time) error {
	var v any
	if at != nil {
		v = ms(*at)
	}
	res, err := d.W.ExecContext(ctx, `UPDATE agents SET expires_at=? WHERE id=? AND revoked_at IS NULL`, v, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// SetAgentProjects replaces an active agent's projects with projectIDs (de-duplicated, in
// order) and returns the projects it had before, sorted. ErrNotFound if there is no such agent
// or it is revoked or expired. Callers validate projectIDs (non-empty, active projects).
func (d *DB) SetAgentProjects(ctx context.Context, id string, projectIDs []string) ([]string, error) {
	tx, err := d.W.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM agents WHERE id=? AND revoked_at IS NULL AND (expires_at IS NULL OR expires_at>?)`,
		id, ms(time.Now())).Scan(&n); err != nil {
		return nil, err
	}
	if n == 0 {
		return nil, ErrNotFound
	}
	rows, err := tx.QueryContext(ctx, `SELECT project_id FROM agent_projects WHERE agent_id=? ORDER BY project_id`, id)
	if err != nil {
		return nil, err
	}
	old := []string{}
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			rows.Close()
			return nil, err
		}
		old = append(old, p)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM agent_projects WHERE agent_id=?`, id); err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	for _, p := range projectIDs {
		if seen[p] {
			continue
		}
		seen[p] = true
		if _, err := tx.ExecContext(ctx, `INSERT INTO agent_projects(agent_id,project_id) VALUES (?,?)`, id, p); err != nil {
			return nil, err
		}
	}
	return old, tx.Commit()
}

// NextAgentExpiry returns the earliest time limit of an agent that is not revoked yet.
func (d *DB) NextAgentExpiry(ctx context.Context) (time.Time, bool, error) {
	var v sql.NullInt64
	if err := d.R.QueryRowContext(ctx, `SELECT MIN(expires_at) FROM agents WHERE expires_at IS NOT NULL AND revoked_at IS NULL`).Scan(&v); err != nil {
		return time.Time{}, false, err
	}
	if !v.Valid {
		return time.Time{}, false, nil
	}
	return fromMS(v.Int64), true, nil
}

// ExpireAgents revokes every agent whose time limit has passed at now (deleting its OAuth
// tokens) and returns them. Idempotent.
func (d *DB) ExpireAgents(ctx context.Context, now time.Time) ([]Agent, error) {
	tx, err := d.W.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, `SELECT `+agentCols+` FROM agents WHERE expires_at IS NOT NULL AND expires_at<=? AND revoked_at IS NULL ORDER BY expires_at, id`, ms(now))
	if err != nil {
		return nil, err
	}
	var out []Agent
	for rows.Next() {
		a, err := scanAgent(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, a)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		if _, err := tx.ExecContext(ctx, `UPDATE agents SET revoked_at=? WHERE id=?`, ms(now), out[i].ID); err != nil {
			return nil, err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM oauth_tokens WHERE agent_id=?`, out[i].ID); err != nil {
			return nil, err
		}
		t := fromMS(ms(now))
		out[i].RevokedAt = &t
	}
	return out, tx.Commit()
}
