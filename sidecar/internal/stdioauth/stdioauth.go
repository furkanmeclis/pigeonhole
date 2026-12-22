// Package stdioauth authenticates the stdio bridge (`pigeonholed mcp-stdio`) without a copied
// token: it reuses a refresh token kept in the Keychain or, failing that, asks Pigeonhole for
// approval with the device flow (RFC 8628) and stores the refresh token it gets. Access tokens
// are refreshed shortly before they expire; every refresh rotates the stored refresh token.
package stdioauth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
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
)

// refreshBefore is how long before expiry an access token is replaced.
const refreshBefore = 2 * time.Minute

// Config configures Start.
type Config struct {
	// Base is the MCP listener's origin, e.g. http://127.0.0.1:47821.
	Base string
	// HTTP defaults to a client with a 30 s timeout.
	HTTP *http.Client
	// Keychain holds the refresh token under Service (account = agent id).
	Keychain keychain.Store
	Service  string
	// ClientName is shown to the owner in the approval dialog.
	ClientName string
	// Out receives the human-readable prompt (stderr).
	Out io.Writer
	// Poll overrides the server's device polling interval (tests). 0 = server value.
	Poll time.Duration
	// Clock defaults to time.Now.
	Clock func() time.Time
}

// Source hands out valid access tokens.
type Source struct {
	c Config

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
	s := &Source{c: c}
	if acc, rt, err := c.Keychain.Get(c.Service); err == nil && rt != "" {
		s.agentID, s.refresh = acc, rt
		err := s.doRefresh(ctx)
		if err == nil {
			return s, nil
		}
		var te *tokenError
		if !errors.As(err, &te) {
			return nil, err // Pigeonhole unreachable: keep the stored token for next time
		}
		// The token is no longer valid (agent revoked, expired): ask again.
		_ = c.Keychain.Delete(c.Service)
		s.refresh, s.agentID = "", ""
	} else if err != nil && !errors.Is(err, keychain.ErrNotFound) {
		return nil, fmt.Errorf("keychain: %w", err)
	}
	if err := s.deviceFlow(ctx); err != nil {
		return nil, err
	}
	return s, nil
}

// Token returns a valid access token, refreshing it when it is about to expire.
func (s *Source) Token(ctx context.Context) (string, error) {
	s.mu.Lock()
	ok := s.access != "" && s.c.Clock().Add(refreshBefore).Before(s.expires)
	tok := s.access
	s.mu.Unlock()
	if ok {
		return tok, nil
	}
	if err := s.doRefresh(ctx); err != nil {
		var te *tokenError
		if errors.As(err, &te) {
			_ = s.c.Keychain.Delete(s.c.Service)
		}
		return "", err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.access, nil
}

// tokenError is an OAuth error answer from the token endpoint (the grant is invalid).
type tokenError struct{ code, desc string }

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
	if err := s.c.Keychain.Set(s.c.Service, agent, tr.RefreshToken); err != nil {
		return fmt.Errorf("keychain: %w", err)
	}
	s.mu.Lock()
	s.agentID, s.access, s.refresh = agent, tr.AccessToken, tr.RefreshToken
	s.expires = s.c.Clock().Add(time.Duration(tr.ExpiresIn) * time.Second)
	s.mu.Unlock()
	return nil
}

func (s *Source) doRefresh(ctx context.Context) error {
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
		return &tokenError{tr.Error, tr.Description}
	}
	return s.accept(tr)
}

func (s *Source) deviceFlow(ctx context.Context) error {
	var start struct {
		DeviceCode string `json:"device_code"`
		UserCode   string `json:"user_code"`
		ExpiresIn  int    `json:"expires_in"`
		Interval   int    `json:"interval"`
		Error      string `json:"error"`
		Desc       string `json:"error_description"`
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.c.Base+oauth.PathDevice,
		strings.NewReader(url.Values{"client_name": {s.c.ClientName}}.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := s.c.HTTP.Do(req)
	if err != nil {
		return err
	}
	err = json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&start)
	resp.Body.Close()
	if err != nil || resp.StatusCode != http.StatusOK || start.DeviceCode == "" {
		if start.Desc != "" {
			return fmt.Errorf("Pigeonhole refused the connection request: %s", start.Desc)
		}
		return fmt.Errorf("Pigeonhole refused the connection request (%d)", resp.StatusCode)
	}
	fmt.Fprintf(s.c.Out, "Approve this connection in Pigeonhole (menu bar). Code: %s\n", start.UserCode)
	interval := s.c.Poll
	if interval <= 0 {
		interval = time.Duration(max(start.Interval, 1)) * time.Second
	}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(interval):
		}
		tr, code, err := s.post(ctx, oauth.PathToken, url.Values{"grant_type": {oauth.GrantDevice}, "device_code": {start.DeviceCode}})
		if err != nil {
			return err
		}
		if code == http.StatusOK {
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
			return ErrDenied
		case "expired_token":
			return ErrExpired
		default:
			return &tokenError{tr.Error, tr.Description}
		}
	}
}
