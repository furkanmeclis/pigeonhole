package app

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/modelcontextprotocol/go-sdk/oauthex"
	"github.com/rs/zerolog"
)

type running struct {
	t        *testing.T
	tok      string
	mcp, ctl int
}

// startApp runs the whole sidecar (no WhatsApp pairing) in a temp home.
func startApp(t *testing.T) *running {
	t.Helper()
	home := t.TempDir()
	t.Setenv("PIGEONHOLE_HOME", home)
	tok := strings.Repeat("k", 40)
	pr, pw := io.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- Run(ctx, Config{ControlToken: tok, Version: "test", Log: zerolog.Nop(), Ready: pw,
			MCPPort: freePort(t), ControlPort: freePort(t)})
		pw.Close()
	}()
	line, err := bufio.NewReader(pr).ReadString('\n')
	if err != nil {
		cancel()
		t.Fatalf("ready line: %v (run: %v)", err, <-done)
	}
	go io.Copy(io.Discard, pr)
	var ready struct {
		MCPPort     int `json:"mcp_port"`
		ControlPort int `json:"control_port"`
	}
	if err := json.Unmarshal([]byte(line), &ready); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(15 * time.Second):
			t.Error("shutdown timed out")
		}
	})
	return &running{t: t, tok: tok, mcp: ready.MCPPort, ctl: ready.ControlPort}
}

func (r *running) control(method, path string, body, out any) int {
	r.t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, fmt.Sprintf("http://127.0.0.1:%d%s", r.ctl, path), rd)
	req.Header.Set("X-Control-Token", r.tok)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		r.t.Fatal(err)
	}
	defer resp.Body.Close()
	if out != nil {
		_ = json.NewDecoder(resp.Body).Decode(out)
	}
	return resp.StatusCode
}

var requestIDRe = regexp.MustCompile(`var id = "([0-9a-f]+)"`)

// TestApp_OAuthRoundTrip drives the real sidecar with the MCP Go SDK's OAuth client: 401 +
// resource metadata, authorization server metadata, dynamic registration, the authorize page,
// owner approval over the control API, PKCE code exchange, then MCP calls with the token.
// Revoking the agent cuts it off.
func TestApp_OAuthRoundTrip(t *testing.T) {
	r := startApp(t)
	var proj struct {
		ID string `json:"id"`
	}
	if c := r.control("POST", "/api/projects", map[string]any{"name": "P", "color": "", "notes": ""}, &proj); c != 201 && c != 200 {
		t.Fatalf("create project: %d", c)
	}
	mcpURL := fmt.Sprintf("http://127.0.0.1:%d/mcp", r.mcp)
	// The "browser": keeps the authorize page's cookie, which status polling requires.
	jar, _ := cookiejar.New(nil)
	noRedirect := &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

	var agentID string
	fetcher := func(ctx context.Context, args *auth.AuthorizationArgs) (*auth.AuthorizationResult, error) {
		// The "browser": open the authorize page.
		resp, err := noRedirect.Get(args.URL)
		if err != nil {
			return nil, err
		}
		page, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		m := requestIDRe.FindSubmatch(page)
		if resp.StatusCode != 200 || m == nil {
			return nil, fmt.Errorf("authorize page %d: %s", resp.StatusCode, page)
		}
		reqID := string(m[1])
		// The owner sees the request in the app and approves it.
		var pending []struct {
			ID         string `json:"id"`
			ClientName string `json:"client_name"`
		}
		r.control("GET", "/api/connect-requests", nil, &pending)
		if len(pending) != 1 || pending[0].ID != reqID || pending[0].ClientName != "Round Trip Client" {
			return nil, fmt.Errorf("pending %+v", pending)
		}
		var appr struct {
			Agent struct {
				ID string `json:"id"`
			} `json:"agent"`
		}
		if c := r.control("POST", "/api/connect-requests/"+reqID+"/approve",
			map[string]any{"name": "round-trip", "project_ids": []string{proj.ID}, "can_write": false}, &appr); c != 200 {
			return nil, fmt.Errorf("approve: %d", c)
		}
		agentID = appr.Agent.ID
		// The page's poll now yields the redirect back to the client.
		var st struct{ Status, Redirect string }
		resp, err = noRedirect.Get(fmt.Sprintf("http://127.0.0.1:%d/oauth/authorize/status?request=%s", r.mcp, reqID))
		if err != nil {
			return nil, err
		}
		_ = json.NewDecoder(resp.Body).Decode(&st)
		resp.Body.Close()
		u, err := url.Parse(st.Redirect)
		if err != nil || st.Status != "approved" {
			return nil, fmt.Errorf("status %+v", st)
		}
		q := u.Query()
		return &auth.AuthorizationResult{Code: q.Get("code"), State: q.Get("state"), Iss: q.Get("iss")}, nil
	}
	h, err := auth.NewAuthorizationCodeHandler(&auth.AuthorizationCodeHandlerConfig{
		DynamicClientRegistrationConfig: &auth.DynamicClientRegistrationConfig{Metadata: &oauthex.ClientRegistrationMetadata{
			ClientName:   "Round Trip Client",
			RedirectURIs: []string{"http://127.0.0.1:33418/callback"},
			GrantTypes:   []string{"authorization_code", "refresh_token"},
		}},
		AuthorizationCodeFetcher: fetcher,
		RequestRefreshToken:      true,
	})
	if err != nil {
		t.Fatal(err)
	}
	cl := mcp.NewClient(&mcp.Implementation{Name: "rt", Version: "1"}, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cs, err := cl.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: mcpURL, OAuthHandler: h, DisableStandaloneSSE: true}, nil)
	if err != nil {
		t.Fatalf("connect with OAuth: %v", err)
	}
	defer cs.Close()
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "hello", Arguments: map[string]any{"client": "rt", "purpose": "test"}})
	if err != nil || res.IsError {
		t.Fatalf("hello: %v %+v", err, res)
	}
	res, err = cs.CallTool(ctx, &mcp.CallToolParams{Name: "list_projects", Arguments: map[string]any{}})
	if err != nil || res.IsError {
		t.Fatalf("list_projects: %v %+v", err, res)
	}
	if b, _ := json.Marshal(res); !strings.Contains(string(b), proj.ID) {
		t.Fatalf("list_projects lacks the granted project: %s", b)
	}
	// Audit trail: requested, approved, token issued.
	var audit []struct{ Action string }
	r.control("GET", "/api/audit?limit=100", nil, &audit)
	seen := map[string]bool{}
	for _, a := range audit {
		seen[a.Action] = true
	}
	for _, a := range []string{"oauth.register", "connect.request", "connect.approve", "oauth.token"} {
		if !seen[a] {
			t.Fatalf("missing audit %s in %+v", a, audit)
		}
	}
	// Revoke: the next call fails.
	if c := r.control("POST", "/api/agents/"+agentID+"/revoke", nil, nil); c != 200 {
		t.Fatalf("revoke %d", c)
	}
	res, err = cs.CallTool(ctx, &mcp.CallToolParams{Name: "list_projects", Arguments: map[string]any{}})
	if err == nil && !res.IsError {
		t.Fatal("call succeeded after revoke")
	}
}

type bearer struct {
	tok string
	rt  http.RoundTripper
}

func (b bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+b.tok)
	return b.rt.RoundTrip(r)
}

// TestApp_ExtensionOffKeepsPipelineBehaviour: with default settings the transcription
// extension is wired but off; hello reports no extensions and the extension API answers.
func TestApp_ExtensionOffKeepsPipelineBehaviour(t *testing.T) {
	r := startApp(t)
	var proj struct {
		ID string `json:"id"`
	}
	r.control("POST", "/api/projects", map[string]any{"name": "P", "color": "", "notes": ""}, &proj)
	var ag struct {
		Token string `json:"token"`
	}
	if c := r.control("POST", "/api/agents", map[string]any{"name": "a", "project_ids": []string{proj.ID}}, &ag); c != 201 || ag.Token == "" {
		t.Fatalf("create agent: %d", c)
	}
	var exts []struct {
		ID      string `json:"id"`
		Enabled bool   `json:"enabled"`
	}
	if c := r.control("GET", "/api/extensions", nil, &exts); c != 200 || len(exts) != 2 || exts[0].ID != "transcribe" || exts[0].Enabled || exts[1].ID != "redact" || exts[1].Enabled {
		t.Fatalf("extensions: %d %+v", c, exts)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cl := mcp.NewClient(&mcp.Implementation{Name: "t", Version: "1"}, nil)
	cs, err := cl.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: fmt.Sprintf("http://127.0.0.1:%d/mcp", r.mcp),
		HTTPClient: &http.Client{Transport: bearer{ag.Token, http.DefaultTransport}}, DisableStandaloneSSE: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "hello", Arguments: map[string]any{"client": "t", "purpose": "test"}})
	if err != nil || res.IsError {
		t.Fatalf("hello: %v %+v", err, res)
	}
	b, _ := json.Marshal(res)
	if strings.Contains(string(b), "extensions") || !strings.Contains(string(b), proj.ID) {
		t.Fatalf("hello: %s", b)
	}
	res, err = cs.CallTool(ctx, &mcp.CallToolParams{Name: "transcribe", Arguments: map[string]any{"message_id": "X"}})
	if err != nil || !res.IsError {
		t.Fatalf("transcribe while off: %v %+v", err, res)
	}
}
