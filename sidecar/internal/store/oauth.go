package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

// OAuthClient is a dynamically registered public OAuth client (RFC 7591).
type OAuthClient struct {
	ID           string
	Name         string
	RedirectURIs []string
	CreatedAt    time.Time
}

// CreateOAuthClient stores a registered client. Validation is the caller's job.
func (d *DB) CreateOAuthClient(ctx context.Context, name string, redirectURIs []string) (OAuthClient, error) {
	id, err := newID()
	if err != nil {
		return OAuthClient{}, err
	}
	b, err := json.Marshal(redirectURIs)
	if err != nil {
		return OAuthClient{}, err
	}
	now := time.Now()
	if _, err := d.W.ExecContext(ctx, `INSERT INTO oauth_clients(id,name,redirect_uris,created_at) VALUES (?,?,?,?)`,
		id, name, string(b), ms(now)); err != nil {
		return OAuthClient{}, err
	}
	return OAuthClient{ID: id, Name: name, RedirectURIs: append([]string(nil), redirectURIs...), CreatedAt: fromMS(ms(now))}, nil
}

// OAuthClient loads a registered client; ErrNotFound if unknown.
func (d *DB) OAuthClient(ctx context.Context, id string) (OAuthClient, error) {
	var c OAuthClient
	var uris string
	var created int64
	err := d.R.QueryRowContext(ctx, `SELECT id,name,redirect_uris,created_at FROM oauth_clients WHERE id=?`, id).
		Scan(&c.ID, &c.Name, &uris, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return OAuthClient{}, ErrNotFound
	}
	if err != nil {
		return OAuthClient{}, err
	}
	if err := json.Unmarshal([]byte(uris), &c.RedirectURIs); err != nil {
		return OAuthClient{}, err
	}
	c.CreatedAt = fromMS(created)
	return c, nil
}

// TokenPair is a freshly issued access + refresh token (plain values: hand them to the client
// once; only their hashes are stored).
type TokenPair struct {
	Agent         Agent
	Access        string
	Refresh       string
	AccessExpires time.Time
}

// IssueTokens issues an access token (valid accessTTL from now) and a refresh token (valid
// refreshTTL) for agentID. clientID binds the refresh token to the client ("" for the stdio
// device flow). Expired tokens are pruned on the way.
func (d *DB) IssueTokens(ctx context.Context, agentID, clientID string, now time.Time, accessTTL, refreshTTL time.Duration) (TokenPair, error) {
	tx, err := d.W.BeginTx(ctx, nil)
	if err != nil {
		return TokenPair{}, err
	}
	defer tx.Rollback()
	tp, err := issueTx(ctx, tx, agentID, clientID, now, accessTTL, refreshTTL)
	if err != nil {
		return TokenPair{}, err
	}
	if err := tx.Commit(); err != nil {
		return TokenPair{}, err
	}
	return tp, nil
}

func issueTx(ctx context.Context, tx *sql.Tx, agentID, clientID string, now time.Time, accessTTL, refreshTTL time.Duration) (TokenPair, error) {
	access, err := newSecret("pha_")
	if err != nil {
		return TokenPair{}, err
	}
	refresh, err := newSecret("phr_")
	if err != nil {
		return TokenPair{}, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM oauth_tokens WHERE expires_at<=?`, ms(time.Now())); err != nil {
		return TokenPair{}, err
	}
	aexp := now.Add(accessTTL)
	for _, r := range []struct {
		tok, kind string
		exp       time.Time
	}{{access, "access", aexp}, {refresh, "refresh", now.Add(refreshTTL)}} {
		if _, err := tx.ExecContext(ctx, `INSERT INTO oauth_tokens(hash,kind,agent_id,client_id,expires_at,created_at) VALUES (?,?,?,?,?,?)`,
			hashToken(r.tok), r.kind, agentID, clientID, ms(r.exp), ms(now)); err != nil {
			return TokenPair{}, err
		}
	}
	return TokenPair{Access: access, Refresh: refresh, AccessExpires: fromMS(ms(aexp))}, nil
}

// RotateRefresh exchanges a refresh token for a new access + refresh pair. The old refresh
// token is deleted (single use). ErrNotFound if the token is unknown, expired, bound to another
// client or its agent is revoked; a token presented by the wrong client is left intact.
func (d *DB) RotateRefresh(ctx context.Context, refresh, clientID string, now time.Time, accessTTL, refreshTTL time.Duration) (TokenPair, error) {
	h := hashToken(refresh)
	tx, err := d.W.BeginTx(ctx, nil)
	if err != nil {
		return TokenPair{}, err
	}
	defer tx.Rollback()
	var agentID, cid string
	var exp int64
	err = tx.QueryRowContext(ctx, `SELECT agent_id,client_id,expires_at FROM oauth_tokens WHERE hash=? AND kind='refresh'`, h).
		Scan(&agentID, &cid, &exp)
	if errors.Is(err, sql.ErrNoRows) {
		return TokenPair{}, ErrNotFound
	}
	if err != nil {
		return TokenPair{}, err
	}
	if cid != clientID {
		return TokenPair{}, ErrNotFound
	}
	if exp <= ms(now) {
		_, _ = tx.ExecContext(ctx, `DELETE FROM oauth_tokens WHERE hash=?`, h)
		_ = tx.Commit()
		return TokenPair{}, ErrNotFound
	}
	ag, err := scanAgent(tx.QueryRowContext(ctx, `SELECT `+agentCols+` FROM agents WHERE id=?`, agentID))
	if errors.Is(err, sql.ErrNoRows) {
		return TokenPair{}, ErrNotFound
	}
	if err != nil {
		return TokenPair{}, err
	}
	if ag.RevokedAt != nil {
		return TokenPair{}, ErrNotFound
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM oauth_tokens WHERE hash=?`, h); err != nil {
		return TokenPair{}, err
	}
	tp, err := issueTx(ctx, tx, agentID, clientID, now, accessTTL, refreshTTL)
	if err != nil {
		return TokenPair{}, err
	}
	if err := tx.Commit(); err != nil {
		return TokenPair{}, err
	}
	tp.Agent = ag
	return tp, nil
}
