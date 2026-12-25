// Package stdioauth authenticates the stdio bridge (`pigeonholed mcp-stdio`) without a copied
// token: it reuses a refresh token kept in the Keychain or, failing that, asks Pigeonhole for
// approval with the device flow (RFC 8628) and stores the refresh token it gets. Access tokens
// are refreshed shortly before they expire; every refresh rotates the stored refresh token.
//
// Each client (by --client-name) has its own Keychain item, so two stdio clients never share or
// overwrite a connection. Refreshes are single-flight: concurrent requests wait for one refresh
// instead of racing with the same refresh token (which the server would treat as reuse).
//
// Two bridges started with the same client name (two windows of one app) share that item. To
// keep them from refreshing with a token the other one has already rotated (reuse detection
// would then revoke the whole connection), every refresh runs under a file lock (flock, in
// PendingDir, keyed by service and account) and first re-reads the Keychain item: if it holds
// a newer refresh token, that one (and its agent id) is used instead.
package stdioauth

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/furkanmeclis/pigeonhole/sidecar/internal/keychain"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/oauth"
)

// Errors from Start.
var (
	ErrDenied  = errors.New("the connection was denied in Pigeonhole")
	ErrExpired = errors.New("the connection request expired; start the client again")
	// ErrRefused: the stored connection is missing or no longer valid (e.g. revoked).
	ErrRefused = errors.New("Pigeonhole no longer accepts this connection")
)

// refreshBefore is how long before expiry an access token is replaced.
const refreshBefore = 2 * time.Minute

// Config configures Start.
type Config struct {
	// Base is the MCP listener's origin, e.g. http://127.0.0.1:47821.
	Base string
	// HTTP defaults to a client with a 30 s timeout.
	HTTP *http.Client
	// Keychain holds the connection under (Service, keychain.ClientAccount(ClientName)).
	Keychain keychain.Store
	Service  string
	// ClientName is shown to the owner in the approval dialog and keys the Keychain item.
	ClientName string
	// PendingDir, if set, keeps a pending device request (0600 file) so a restart while the
	// owner has not answered yet resumes the same request instead of opening a new one. It
	// also holds the lock files that serialize refreshes across processes; without it,
	// refreshes are only serialized within this process.
	PendingDir string
	// Out receives the human-readable prompt (stderr).
	Out io.Writer
	// Poll overrides the server's device polling interval (tests). 0 = server value.
	Poll time.Duration
	// Clock defaults to time.Now.
	Clock func() time.Time
	// NoPrompt makes Start fail with ErrRefused instead of asking the owner for approval.
	NoPrompt bool
	// OnPending, if set, is called when the owner is asked, with the code of the request.
	OnPending func(code string)
}

// stored is the Keychain secret of one client.
type stored struct {
	AgentID      string `json:"agent_id"`
	RefreshToken string `json:"refresh_token"`
}

// Source hands out valid access tokens.
type Source struct {
	c       Config
	account string

	refreshMu sync.Mutex // single-flight refreshes

	mu      sync.Mutex
	agentID string
	access  string
	expires time.Time
	refresh string
}

type tokenResp struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	ExpiresIn    int    `json:"expires_in"`
	AgentID      string `json:"agent_id"`
	Error        string `json:"error"`
	Description  string `json:"error_description"`
}

// Start returns a Source with a valid access token, approving through Pigeonhole if needed.
// It blocks until the owner approves or denies (or the request expires, or ctx ends).
func Start(ctx context.Context, c Config) (*Source, error) {
	if c.HTTP == nil {
		c.HTTP = &http.Client{Timeout: 30 * time.Second}
	}
	if c.Clock == nil {
		c.Clock = time.Now
	}
	if c.Out == nil {
		c.Out = io.Discard
	}
	s := &Source{c: c, account: keychain.ClientAccount(c.ClientName)}
	s.dropLegacyOnce()
	raw, err := c.Keychain.Get(c.Service, s.account)
	switch {
	case err == nil:
		var st stored
		if json.Unmarshal([]byte(raw), &st) == nil && st.RefreshToken != "" {
			s.agentID, s.refresh = st.AgentID, st.RefreshToken
			err := s.refreshLocked(ctx)
			if err == nil {
				return s, nil
			}
			var te *tokenError
			if !errors.As(err, &te) {
				return nil, err // Pigeonhole unreachable: keep the stored token for next time
			}
			// The token is no longer valid (agent revoked, expired, reused): ask again.
			// (refreshLocked already removed it from the Keychain if it was still stored.)
			s.refresh, s.agentID = "", ""
		}
	case !errors.Is(err, keychain.ErrNotFound):
		return nil, fmt.Errorf("keychain: %w", err)
	}
	if c.NoPrompt {
		return nil, ErrRefused
	}
	if err := s.deviceFlow(ctx); err != nil {
		return nil, err
	}
	return s, nil
}

// dropLegacyOnce removes Keychain items from before per-client accounts (they hold an
// unusable refresh token). Best effort and attempted once: a marker file in PendingDir
// records the attempt, so a delete that keeps failing (e.g. an item this executable may not
// touch) does not cost a Keychain round trip, or a message, on every launch. Without
// PendingDir it is attempted on every start. It never fails Start.
func (s *Source) dropLegacyOnce() {
	marker := ""
	if s.c.PendingDir != "" {
		h := sha256.Sum256([]byte(s.c.Service))
		marker = filepath.Join(s.c.PendingDir, "legacy-keychain-"+hex.EncodeToString(h[:8])+".done")
		if _, err := os.Lstat(marker); err == nil {
			return
		}
	}
	if err := keychain.DropLegacy(s.c.Keychain, s.c.Service); err != nil {
		fmt.Fprintf(s.c.Out, "Pigeonhole: could not remove an old Keychain item (not retried): %v\n", err)
	}
	if marker != "" {
		_ = os.WriteFile(marker, nil, 0o600)
	}
}

func (s *Source) valid() (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.access, s.access != "" && s.c.Clock().Add(refreshBefore).Before(s.expires)
}

// Token returns a valid access token, refreshing it when it is about to expire. Concurrent
// callers share one refresh.
func (s *Source) Token(ctx context.Context) (string, error) {
	if tok, ok := s.valid(); ok {
		return tok, nil
	}
	s.refreshMu.Lock()
	defer s.refreshMu.Unlock()
	if tok, ok := s.valid(); ok { // another caller refreshed while we waited
		return tok, nil
	}
	if err := s.refreshLocked(ctx); err != nil {
		return "", err
	}
	tok, _ := s.valid()
	return tok, nil
}

// dropIfStored deletes the Keychain item only if it still holds the refresh token that failed:
// a newer token written meanwhile (another process, another refresh) is kept.
func (s *Source) dropIfStored(failed string) {
	raw, err := s.c.Keychain.Get(s.c.Service, s.account)
	if err != nil {
		return
	}
	var st stored
	if json.Unmarshal([]byte(raw), &st) == nil && st.RefreshToken != failed {
		return
	}
	_ = s.c.Keychain.Delete(s.c.Service, s.account)
}

// tokenError is an OAuth error answer from the token endpoint (the grant is invalid).
type tokenError struct{ code, desc string }

func (e *tokenError) Is(target error) bool { return target == ErrRefused }

func (e *tokenError) Error() string {
	if e.desc != "" {
		return e.code + ": " + e.desc
	}
	return e.code
}

func (s *Source) post(ctx context.Context, path string, form url.Values) (tokenResp, int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.c.Base+path, strings.NewReader(form.Encode()))
	if err != nil {
		return tokenResp{}, 0, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := s.c.HTTP.Do(req)
	if err != nil {
		return tokenResp{}, 0, err
	}
	defer resp.Body.Close()
	var tr tokenResp
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&tr); err != nil {
		return tokenResp{}, resp.StatusCode, fmt.Errorf("Pigeonhole answered %d", resp.StatusCode)
	}
	return tr, resp.StatusCode, nil
}

// accept stores a token answer (refresh token to the keychain first).
func (s *Source) accept(tr tokenResp) error {
	if tr.AccessToken == "" || tr.RefreshToken == "" {
		return errors.New("Pigeonhole returned no token")
	}
	s.mu.Lock()
	agent := tr.AgentID
	if agent == "" {
		agent = s.agentID
	}
	s.mu.Unlock()
	b, _ := json.Marshal(stored{AgentID: agent, RefreshToken: tr.RefreshToken})
	if err := s.c.Keychain.Set(s.c.Service, s.account, string(b)); err != nil {
		return fmt.Errorf("keychain: %w", err)
	}
	s.mu.Lock()
	s.agentID, s.access, s.refresh = agent, tr.AccessToken, tr.RefreshToken
	s.expires = s.c.Clock().Add(time.Duration(tr.ExpiresIn) * time.Second)
	s.mu.Unlock()
	return nil
}

// refreshLocked rotates the refresh token. Callers hold refreshMu (or own s exclusively).
// Across processes it holds the item's lock file while it re-reads the Keychain, refreshes
// and writes the new token back. An invalid token is removed from the Keychain if it is
// still the stored one.
func (s *Source) refreshLocked(ctx context.Context) error {
	if p := s.lockPath(); p != "" {
		unlock, err := lockFile(ctx, p)
		if err != nil {
			return fmt.Errorf("refresh lock: %w", err)
		}
		defer unlock()
	}
	s.adoptStored()
	s.mu.Lock()
	rt := s.refresh
	s.mu.Unlock()
	if rt == "" {
		return &tokenError{code: "invalid_grant"}
	}
	tr, code, err := s.post(ctx, oauth.PathToken, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {rt}})
	if err != nil {
		return err
	}
	if code != http.StatusOK {
		// Only a refusal of the token itself drops it; a busy or failing server (429, 5xx)
		// is transient and the stored token is kept for the next attempt.
		if code != http.StatusBadRequest && code != http.StatusUnauthorized {
			return fmt.Errorf("refresh: Pigeonhole answered %d", code)
		}
		s.dropIfStored(rt)
		return &tokenError{tr.Error, tr.Description}
	}
	return s.accept(tr)
}

// adoptStored switches to the Keychain item's refresh token (and agent id) if another bridge
// with the same client name has rotated it since this Source last read or wrote it.
func (s *Source) adoptStored() {
	raw, err := s.c.Keychain.Get(s.c.Service, s.account)
	if err != nil {
		return
	}
	var st stored
	if json.Unmarshal([]byte(raw), &st) != nil || st.RefreshToken == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if st.RefreshToken != s.refresh {
		s.refresh, s.agentID = st.RefreshToken, st.AgentID
	}
}

// lockPath is the lock file of this Source's Keychain item ("" without PendingDir).
func (s *Source) lockPath() string {
	if s.c.PendingDir == "" {
		return ""
	}
	h := sha256.Sum256([]byte(s.c.Service + "\n" + s.account))
	return filepath.Join(s.c.PendingDir, "refresh-"+hex.EncodeToString(h[:8])+".lock")
}

// pending is a device request waiting for the owner, kept across restarts.
type pending struct {
	DeviceCode string    `json:"device_code"`
	UserCode   string    `json:"user_code"`
	Interval   int       `json:"interval"`
	Expires    time.Time `json:"expires"`
}

func (s *Source) pendingPath() string {
	if s.c.PendingDir == "" {
		return ""
	}
	h := sha256.Sum256([]byte(s.c.Base + "\n" + s.account))
	return filepath.Join(s.c.PendingDir, "device-"+hex.EncodeToString(h[:8])+".json")
}

func (s *Source) loadPending() (pending, bool) {
	p := s.pendingPath()
	if p == "" {
		return pending{}, false
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return pending{}, false
	}
	var pd pending
	if json.Unmarshal(b, &pd) != nil || pd.DeviceCode == "" || !s.c.Clock().Before(pd.Expires) {
		_ = os.Remove(p)
		return pending{}, false
	}
	return pd, true
}

func (s *Source) savePending(pd pending) {
	p := s.pendingPath()
	if p == "" {
		return
	}
	b, _ := json.Marshal(pd)
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err == nil {
		_ = os.Rename(tmp, p)
	}
}

func (s *Source) clearPending() {
	if p := s.pendingPath(); p != "" {
		_ = os.Remove(p)
	}
}

func (s *Source) startDevice(ctx context.Context) (pending, error) {
	var start struct {
		DeviceCode string `json:"device_code"`
		UserCode   string `json:"user_code"`
		ExpiresIn  int    `json:"expires_in"`
		Interval   int    `json:"interval"`
		Desc       string `json:"error_description"`
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.c.Base+oauth.PathDevice,
		strings.NewReader(url.Values{"client_name": {s.c.ClientName}}.Encode()))
	if err != nil {
		return pending{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := s.c.HTTP.Do(req)
	if err != nil {
		return pending{}, err
	}
	err = json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&start)
	resp.Body.Close()
	if err != nil || resp.StatusCode != http.StatusOK || start.DeviceCode == "" {
		if start.Desc != "" {
			return pending{}, fmt.Errorf("Pigeonhole refused the connection request: %s", start.Desc)
		}
		return pending{}, fmt.Errorf("Pigeonhole refused the connection request (%d)", resp.StatusCode)
	}
	pd := pending{DeviceCode: start.DeviceCode, UserCode: start.UserCode, Interval: start.Interval,
		Expires: s.c.Clock().Add(time.Duration(start.ExpiresIn) * time.Second)}
	s.savePending(pd)
	return pd, nil
}

func (s *Source) deviceFlow(ctx context.Context) error {
	pd, resumed := s.loadPending()
	if !resumed {
		var err error
		if pd, err = s.startDevice(ctx); err != nil {
			return err
		}
	}
	if resumed {
		fmt.Fprintf(s.c.Out, "Still waiting for approval in Pigeonhole (menu bar). Code: %s\n", pd.UserCode)
	} else {
		fmt.Fprintf(s.c.Out, "Approve this connection in Pigeonhole (menu bar). Code: %s\n", pd.UserCode)
	}
	if s.c.OnPending != nil {
		s.c.OnPending(pd.UserCode)
	}
	interval := s.c.Poll
	if interval <= 0 {
		interval = time.Duration(max(pd.Interval, 1)) * time.Second
	}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err() // keep the pending file: a restart resumes this request
		case <-time.After(interval):
		}
		tr, code, err := s.post(ctx, oauth.PathToken, url.Values{"grant_type": {oauth.GrantDevice}, "device_code": {pd.DeviceCode}})
		if err != nil {
			return err
		}
		if code == http.StatusOK {
			s.clearPending()
			if err := s.accept(tr); err != nil {
				return err
			}
			fmt.Fprintln(s.c.Out, "Approved in Pigeonhole.")
			return nil
		}
		switch tr.Error {
		case "authorization_pending":
		case "slow_down":
			interval += time.Second
		case "access_denied":
			s.clearPending()
			return ErrDenied
		case "expired_token":
			s.clearPending()
			return ErrExpired
		default:
			s.clearPending()
			if resumed && tr.Error == "invalid_grant" { // Pigeonhole restarted: ask afresh
				return s.deviceFlow(ctx)
			}
			return &tokenError{tr.Error, tr.Description}
		}
	}
}
