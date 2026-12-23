package oauth

import (
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/peerproc"

	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/furkanmeclis/pigeonhole/sidecar/internal/store"
)

// Endpoint paths (served on the MCP listener, next to /mcp).
const (
	PathResourceMeta    = "/.well-known/oauth-protected-resource"
	PathResourceMetaMCP = "/.well-known/oauth-protected-resource/mcp"
	PathServerMeta      = "/.well-known/oauth-authorization-server"
	PathRegister        = "/oauth/register"
	PathAuthorize       = "/oauth/authorize"
	PathAuthorizeStatus = "/oauth/authorize/status"
	PathToken           = "/oauth/token"
	PathDevice          = "/oauth/device"

	// GrantDevice is the RFC 8628 grant type.
	GrantDevice = "urn:ietf:params:oauth:grant-type:device_code"
)

const maxFormBody = 64 << 10

// Routes registers the OAuth endpoints on mux. The mux must sit behind the loopback Host
// guard (control.GuardHost); this adds the Origin check.
func (b *Broker) Routes(mux *http.ServeMux) {
	h := func(pattern string, fn http.HandlerFunc) { mux.Handle(pattern, sameOrigin(fn)) }
	h("GET "+PathResourceMeta, b.resourceMeta)
	h("GET "+PathResourceMetaMCP, b.resourceMeta)
	h("GET "+PathServerMeta, b.serverMeta)
	h("POST "+PathRegister, b.register)
	h("GET "+PathAuthorize, b.authorize)
	h("GET "+PathAuthorizeStatus, b.authorizeStatus)
	h("POST "+PathToken, b.token)
	h("POST "+PathDevice, b.deviceStart)
	h("GET "+PathDevice, b.devicePage)
}

// Base is the issuer URL for a request ("http://127.0.0.1:47821"). Host was validated by the
// loopback Host guard.
func Base(r *http.Request) string { return "http://" + r.Host }

// ResourceMetadataURL is the RFC 9728 metadata URL for the MCP endpoint, used in the
// WWW-Authenticate challenge of /mcp.
func ResourceMetadataURL(r *http.Request) string { return Base(r) + PathResourceMetaMCP }

// sameOrigin rejects cross-origin browser requests: MCP clients send no Origin; the authorize
// page's own polling is same-origin.
func sameOrigin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if o := r.Header.Get("Origin"); o != "" && o != Base(r) {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "forbidden"})
			return
		}
		next.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	h := w.Header()
	h.Set("Content-Type", "application/json")
	h.Set("Cache-Control", "no-store")
	h.Set("Pragma", "no-cache")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func oauthErr(w http.ResponseWriter, code int, errCode, desc string) {
	m := map[string]string{"error": errCode}
	if desc != "" {
		m["error_description"] = desc
	}
	writeJSON(w, code, m)
}

// ---------------------------------------------------------------------------
// metadata

func (b *Broker) resourceMeta(w http.ResponseWriter, r *http.Request) {
	base := Base(r)
	writeJSON(w, http.StatusOK, map[string]any{
		"resource":                 base + "/mcp",
		"authorization_servers":    []string{base},
		"bearer_methods_supported": []string{"header"},
		"resource_name":            "Pigeonhole",
	})
}

func (b *Broker) serverMeta(w http.ResponseWriter, r *http.Request) {
	base := Base(r)
	writeJSON(w, http.StatusOK, map[string]any{
		"issuer":                                         base,
		"authorization_endpoint":                         base + PathAuthorize,
		"token_endpoint":                                 base + PathToken,
		"registration_endpoint":                          base + PathRegister,
		"device_authorization_endpoint":                  base + PathDevice,
		"response_types_supported":                       []string{"code"},
		"grant_types_supported":                          []string{"authorization_code", "refresh_token", GrantDevice},
		"code_challenge_methods_supported":               []string{"S256"},
		"token_endpoint_auth_methods_supported":          []string{"none"},
		"authorization_response_iss_parameter_supported": true,
	})
}

// ---------------------------------------------------------------------------
// dynamic client registration (RFC 7591)

// loopbackRedirect reports whether u is an acceptable redirect URI: http on 127.0.0.1,
// localhost or [::1], no fragment, no user info.
func loopbackRedirect(u string) bool {
	if len(u) > 512 {
		return false
	}
	p, err := url.Parse(u)
	if err != nil || p.Scheme != "http" || p.Fragment != "" || p.User != nil || p.Opaque != "" {
		return false
	}
	switch strings.ToLower(p.Hostname()) {
	case "127.0.0.1", "localhost", "::1":
		return true
	}
	return false
}

func (b *Broker) allowRegistration() bool { return b.allow(&b.regTimes) }

// allow is a sliding one-minute window of RegistrationsPerMinute events.
func (b *Broker) allow(times *[]time.Time) bool {
	now := b.d.Clock()
	b.mu.Lock()
	defer b.mu.Unlock()
	keep := (*times)[:0]
	for _, t := range *times {
		if now.Sub(t) < time.Minute {
			keep = append(keep, t)
		}
	}
	*times = keep
	if len(*times) >= RegistrationsPerMinute {
		return false
	}
	*times = append(*times, now)
	return true
}

// identify names the peer process of r, or nil (display only).
func (b *Broker) identify(r *http.Request) *peerproc.Info {
	p, err := b.d.Identify(r)
	if err != nil {
		return nil
	}
	return &p
}

func (b *Broker) register(w http.ResponseWriter, r *http.Request) {
	var in struct {
		RedirectURIs []string `json:"redirect_uris"`
		ClientName   string   `json:"client_name"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxFormBody)
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		oauthErr(w, http.StatusBadRequest, "invalid_client_metadata", "invalid JSON")
		return
	}
	if len(in.RedirectURIs) == 0 || len(in.RedirectURIs) > 5 {
		oauthErr(w, http.StatusBadRequest, "invalid_redirect_uri", "1 to 5 redirect_uris required")
		return
	}
	for _, u := range in.RedirectURIs {
		if !loopbackRedirect(u) {
			oauthErr(w, http.StatusBadRequest, "invalid_redirect_uri", "redirect URIs must be http loopback (127.0.0.1, localhost or [::1])")
			return
		}
	}
	if !b.allowRegistration() {
		b.audit(store.Entry{Actor: AuditActor, Action: "oauth.register", Result: "denied", Detail: "rate limited"})
		w.Header().Set("Retry-After", "60")
		oauthErr(w, http.StatusTooManyRequests, "temporarily_unavailable", "too many registrations")
		return
	}
	name := CleanClientName(in.ClientName)
	c, err := b.d.Store.CreateOAuthClient(r.Context(), name, in.RedirectURIs)
	if err != nil {
		b.d.Log.Error().Err(err).Msg("oauth: register")
		oauthErr(w, http.StatusInternalServerError, "server_error", "")
		return
	}
	if p := b.identify(r); p != nil {
		b.mu.Lock()
		if len(b.clientProc) >= maxClientProc {
			for k := range b.clientProc { // drop an arbitrary old entry
				delete(b.clientProc, k)
				break
			}
		}
		b.clientProc[c.ID] = *p
		b.mu.Unlock()
	}
	b.audit(store.Entry{Actor: AuditActor, Action: "oauth.register", Target: c.ID, Result: "ok", Detail: "client=" + quote(name)})
	writeJSON(w, http.StatusCreated, map[string]any{
		"client_id":                  c.ID,
		"client_id_issued_at":        c.CreatedAt.Unix(),
		"client_name":                name,
		"redirect_uris":              c.RedirectURIs,
		"grant_types":                []string{"authorization_code", "refresh_token"},
		"response_types":             []string{"code"},
		"token_endpoint_auth_method": "none",
	})
}

func quote(s string) string { b, _ := json.Marshal(s); return string(b) }

// ---------------------------------------------------------------------------
// authorization code flow

func (b *Broker) authorize(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	lang := pageLang(r)
	c, err := b.d.Store.OAuthClient(r.Context(), q.Get("client_id"))
	if err != nil {
		renderPage(w, http.StatusBadRequest, pageData{Lang: lang, State: "error", Message: msg(lang, "badClient")})
		return
	}
	redirect := q.Get("redirect_uri")
	if !contains(c.RedirectURIs, redirect) {
		// Never redirect to an unregistered URI.
		renderPage(w, http.StatusBadRequest, pageData{Lang: lang, State: "error", Message: msg(lang, "badRedirect")})
		return
	}
	state := q.Get("state")
	fail := func(code, desc string) {
		http.Redirect(w, r, redirectWith(redirect, map[string]string{"error": code, "error_description": desc, "state": state, "iss": Base(r)}), http.StatusFound)
	}
	if q.Get("response_type") != "code" {
		fail("unsupported_response_type", "response_type must be code")
		return
	}
	challenge := q.Get("code_challenge")
	if q.Get("code_challenge_method") != "S256" || len(challenge) < 43 || len(challenge) > 128 {
		fail("invalid_request", "PKCE with code_challenge_method=S256 is required")
		return
	}
	if res := q.Get("resource"); res != "" && !validResource(res) {
		fail("invalid_target", "unknown resource")
		return
	}
	// A reload of the page reuses the open request.
	b.mu.Lock()
	var req *request
	for _, x := range b.reqs {
		if x.status == StatusPending && x.kind == KindOAuth && x.clientID == c.ID && x.challenge == challenge && x.redirectURI == redirect && x.state == state {
			req = x
			break
		}
	}
	b.mu.Unlock()
	created := req == nil
	if created {
		key, kerr := randToken()
		if kerr != nil {
			renderPage(w, http.StatusInternalServerError, pageData{Lang: lang, State: "error", Message: msg(lang, "internal")})
			return
		}
		req, err = b.newRequest(KindOAuth, c.ID, c.Name, func(x *request) {
			x.redirectURI, x.state, x.challenge, x.statusKey = redirect, state, challenge, key
			if p, ok := b.clientProc[c.ID]; ok {
				x.process = &p
			}
		})
		if errors.Is(err, ErrTooMany) {
			renderPage(w, http.StatusTooManyRequests, pageData{Lang: lang, State: "error", Message: msg(lang, "tooMany")})
			return
		}
		if err != nil {
			renderPage(w, http.StatusInternalServerError, pageData{Lang: lang, State: "error", Message: msg(lang, "internal")})
			return
		}
	}
	// Only the browser that opened the request may learn the outcome (and the code): status
	// polling needs the cookie, and it is set once, when the request is created. A reload in
	// that browser still sends it; another local process replaying the same authorize URL
	// reuses the request but gets no cookie.
	if created {
		http.SetCookie(w, &http.Cookie{Name: statusCookie(req.id), Value: req.statusKey, Path: "/oauth",
			HttpOnly: true, SameSite: http.SameSiteStrictMode, MaxAge: int(PendingTTL/time.Second) + 120})
	}
	renderPage(w, http.StatusOK, pageData{Lang: lang, State: "pending", Client: req.clientName, Code: req.match, RequestID: req.id, Message: msg(lang, "approveIn")})
}

func statusCookie(id string) string { return "ph_authz_" + id }

// validResource accepts the MCP endpoint on a loopback host.
func validResource(s string) bool {
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "http" || strings.TrimSuffix(u.Path, "/") != "/mcp" {
		return false
	}
	switch strings.ToLower(u.Hostname()) {
	case "127.0.0.1", "localhost", "::1":
		return true
	}
	return false
}

func contains(xs []string, s string) bool {
	for _, x := range xs {
		if x == s {
			return true
		}
	}
	return false
}

func redirectWith(base string, params map[string]string) string {
	u, _ := url.Parse(base)
	q := u.Query()
	for k, v := range params {
		if v != "" {
			q.Set(k, v)
		}
	}
	u.RawQuery = q.Encode()
	return u.String()
}

// authorizeStatus is polled by the authorize page: {status, redirect?}.
func (b *Broker) authorizeStatus(w http.ResponseWriter, r *http.Request) {
	b.Sweep()
	id := r.URL.Query().Get("request")
	b.mu.Lock()
	req, ok := b.reqs[id]
	var key string
	if c, err := r.Cookie(statusCookie(id)); err == nil {
		key = c.Value
	}
	if !ok || req.kind != KindOAuth || req.statusKey == "" ||
		subtle.ConstantTimeCompare([]byte(key), []byte(req.statusKey)) != 1 {
		b.mu.Unlock()
		writeJSON(w, http.StatusNotFound, map[string]string{"status": StatusExpired})
		return
	}
	out := map[string]string{"status": req.status}
	iss := Base(r)
	switch req.status {
	case StatusApproved:
		if req.codeUsed || !b.d.Clock().Before(req.codeExpires) {
			out["status"] = StatusExpired
			break
		}
		out["redirect"] = redirectWith(req.redirectURI, map[string]string{"code": req.authCode, "state": req.state, "iss": iss})
	case StatusDenied:
		out["redirect"] = redirectWith(req.redirectURI, map[string]string{"error": "access_denied", "error_description": "denied in Pigeonhole", "state": req.state, "iss": iss})
	case StatusExpired:
		out["redirect"] = redirectWith(req.redirectURI, map[string]string{"error": "access_denied", "error_description": "request expired", "state": req.state, "iss": iss})
	}
	b.mu.Unlock()
	writeJSON(w, http.StatusOK, out)
}

// ---------------------------------------------------------------------------
// token endpoint

func pkceS256(verifier string) string {
	h := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(h[:])
}

func (b *Broker) token(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxFormBody)
	if err := r.ParseForm(); err != nil {
		oauthErr(w, http.StatusBadRequest, "invalid_request", "invalid form")
		return
	}
	switch r.PostForm.Get("grant_type") {
	case "authorization_code":
		b.codeGrant(w, r)
	case "refresh_token":
		b.refreshGrant(w, r)
	case GrantDevice:
		b.deviceGrant(w, r)
	default:
		oauthErr(w, http.StatusBadRequest, "unsupported_grant_type", "")
	}
}

func (b *Broker) issue(ctx context.Context, w http.ResponseWriter, ag store.Agent, clientID, action string) {
	tp, err := b.d.Store.IssueTokens(ctx, ag.ID, clientID, b.d.Clock(), AccessTTL, RefreshTTL)
	if err != nil {
		b.d.Log.Error().Err(err).Msg("oauth: issue tokens")
		oauthErr(w, http.StatusInternalServerError, "server_error", "")
		return
	}
	b.audit(store.Entry{Actor: ag.Name, Action: action, Target: ag.ID, Result: "ok"})
	writeTokens(w, tp, ag.ID)
}

func writeTokens(w http.ResponseWriter, tp store.TokenPair, agentID string) {
	writeJSON(w, http.StatusOK, map[string]any{
		"access_token":  tp.Access,
		"token_type":    "Bearer",
		"expires_in":    int(AccessTTL / time.Second),
		"refresh_token": tp.Refresh,
		"agent_id":      agentID,
	})
}

func (b *Broker) codeGrant(w http.ResponseWriter, r *http.Request) {
	f := r.PostForm
	code := f.Get("code")
	b.mu.Lock()
	req, ok := b.codes[code]
	if ok {
		// Single use: the first redemption attempt consumes the code, right or wrong.
		delete(b.codes, code)
		req.codeUsed = true
	}
	b.mu.Unlock()
	fail := func(desc string) {
		b.audit(store.Entry{Actor: AuditActor, Action: "oauth.token", Result: "denied", Detail: desc})
		oauthErr(w, http.StatusBadRequest, "invalid_grant", desc)
		if ok { // the consumed code can never be redeemed: drop its agent
			b.discard(req, "code redemption failed: "+desc)
		}
	}
	switch {
	case !ok:
		fail("unknown or used code")
	case !b.d.Clock().Before(req.codeExpires):
		fail("code expired")
	case f.Get("client_id") != req.clientID:
		fail("client mismatch")
	case f.Get("redirect_uri") != req.redirectURI:
		fail("redirect_uri mismatch")
	case subtle.ConstantTimeCompare([]byte(pkceS256(f.Get("code_verifier"))), []byte(req.challenge)) != 1:
		fail("PKCE verification failed")
	default:
		// The agent may have been revoked between approval and redemption.
		if _, err := b.agentLive(r.Context(), req.agent.ID); err != nil || !b.claim(req) {
			fail("agent revoked")
			return
		}
		b.issue(r.Context(), w, req.agent, req.clientID, "oauth.token")
	}
}

func (b *Broker) agentLive(ctx context.Context, id string) (store.Agent, error) {
	return b.d.Store.AgentByID(ctx, id)
}

func (b *Broker) refreshGrant(w http.ResponseWriter, r *http.Request) {
	f := r.PostForm
	tp, err := b.d.Store.RotateRefresh(r.Context(), f.Get("refresh_token"), f.Get("client_id"), b.d.Clock(), AccessTTL, RefreshTTL)
	var reuse *store.RefreshReuseError
	if errors.As(err, &reuse) {
		b.audit(store.Entry{Actor: AuditActor, Action: "oauth.refresh", Target: reuse.AgentID, Result: "reuse",
			Detail: "a used refresh token was presented again; all tokens of this connection were revoked"})
		oauthErr(w, http.StatusBadRequest, "invalid_grant", "invalid refresh token")
		return
	}
	if errors.Is(err, store.ErrNotFound) {
		b.audit(store.Entry{Actor: AuditActor, Action: "oauth.refresh", Result: "denied", Detail: "invalid refresh token"})
		oauthErr(w, http.StatusBadRequest, "invalid_grant", "invalid refresh token")
		return
	}
	if err != nil {
		b.d.Log.Error().Err(err).Msg("oauth: refresh")
		oauthErr(w, http.StatusInternalServerError, "server_error", "")
		return
	}
	b.audit(store.Entry{Actor: tp.Agent.Name, Action: "oauth.refresh", Target: tp.Agent.ID, Result: "ok"})
	writeTokens(w, tp, tp.Agent.ID)
}

// ---------------------------------------------------------------------------
// device flow (RFC 8628) for the stdio bridge

func (b *Broker) deviceStart(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxFormBody)
	if err := r.ParseForm(); err != nil {
		oauthErr(w, http.StatusBadRequest, "invalid_request", "invalid form")
		return
	}
	if !b.allow(&b.devTimes) {
		b.audit(store.Entry{Actor: AuditActor, Action: "connect.request", Result: "denied", Detail: "device requests rate limited"})
		w.Header().Set("Retry-After", "60")
		oauthErr(w, http.StatusTooManyRequests, "slow_down", "too many connection requests")
		return
	}
	dc, err := randToken()
	if err != nil {
		oauthErr(w, http.StatusInternalServerError, "server_error", "")
		return
	}
	dh := sha256Hex(dc)
	proc := b.identify(r)
	req, err := b.newRequest(KindDevice, "", CleanClientName(r.PostForm.Get("client_name")), func(x *request) {
		x.deviceHash, x.process = dh, proc
		b.devices[dh] = x
	})
	if errors.Is(err, ErrTooMany) {
		w.Header().Set("Retry-After", "60")
		oauthErr(w, http.StatusTooManyRequests, "slow_down", "too many pending requests")
		return
	}
	if err != nil {
		oauthErr(w, http.StatusInternalServerError, "server_error", "")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"device_code":      dc,
		"user_code":        req.match,
		"verification_uri": Base(r) + PathDevice,
		"expires_in":       int(PendingTTL / time.Second),
		"interval":         max(1, int(b.d.DeviceInterval/time.Second)),
	})
}

func (b *Broker) deviceGrant(w http.ResponseWriter, r *http.Request) {
	b.Sweep()
	dh := sha256Hex(r.PostForm.Get("device_code"))
	b.mu.Lock()
	req, ok := b.devices[dh]
	if !ok {
		b.mu.Unlock()
		oauthErr(w, http.StatusBadRequest, "invalid_grant", "unknown device code")
		return
	}
	status, ag := req.status, req.agent
	now := b.d.Clock()
	tooFast := status == StatusPending && !req.lastPoll.IsZero() && now.Sub(req.lastPoll) < b.d.DeviceInterval/2
	req.lastPoll = now
	if status == StatusApproved || status == StatusDenied || status == StatusExpired {
		delete(b.devices, dh) // single use
	}
	b.mu.Unlock()
	if tooFast { // RFC 8628 §3.5: polling faster than the interval
		oauthErr(w, http.StatusBadRequest, "slow_down", "poll at most every interval seconds")
		return
	}
	switch status {
	case StatusPending:
		oauthErr(w, http.StatusBadRequest, "authorization_pending", "approve the request in Pigeonhole")
	case StatusDenied:
		oauthErr(w, http.StatusBadRequest, "access_denied", "denied in Pigeonhole")
	case StatusExpired:
		oauthErr(w, http.StatusBadRequest, "expired_token", "request expired")
	default:
		if _, err := b.agentLive(r.Context(), ag.ID); err != nil || !b.claim(req) {
			oauthErr(w, http.StatusBadRequest, "access_denied", "agent revoked")
			return
		}
		b.issue(r.Context(), w, ag, "", "oauth.token")
	}
}

func (b *Broker) devicePage(w http.ResponseWriter, r *http.Request) {
	lang := pageLang(r)
	renderPage(w, http.StatusOK, pageData{Lang: lang, State: "info", Message: msg(lang, "deviceInfo")})
}
