package control

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/furkanmeclis/pigeonhole/sidecar/internal/clients"
)

func withClients(t *testing.T, e *apiEnv) string {
	t.Helper()
	home := t.TempDir()
	e.api.d.Clients = &clients.Manager{Env: clients.Env{
		Home: home, GOOS: "darwin",
		Getenv:   func(string) string { return "" },
		LookPath: func(string) (string, error) { return "", errors.New("no") },
		Now:      time.Now,
	}}
	e.api.d.BridgePath = "/Applications/Pigeonhole.app/Contents/MacOS/pigeonholed"
	e.api.SetMCPPort(47821)
	return home
}

func TestAPI_Clients(t *testing.T) {
	e := newAPIEnv(t)
	home := withClients(t, e)
	cfg := filepath.Join(home, ".cursor", "mcp.json")
	if err := os.MkdirAll(filepath.Dir(cfg), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfg, []byte(`{"mcpServers":{"pigeonhole":{"url":"https://example.com/mcp"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}

	var list clientsView
	e.ok("GET", "/api/clients", nil, &list)
	if list.MCPURL != "http://127.0.0.1:47821/mcp" || len(list.Clients) != len(clients.IDs()) {
		t.Fatalf("list = %+v", list)
	}
	byID := map[string]clients.Status{}
	for _, c := range list.Clients {
		byID[c.ID] = c
	}
	if byID["cursor"].State != clients.StateConflict || byID["codex"].State != clients.StateNotInstalled {
		t.Fatalf("states = %+v", byID)
	}

	code, b := e.req("POST", "/api/clients/cursor/connect", nil, nil)
	var conflict struct{ Code, Existing string }
	_ = json.Unmarshal(b, &conflict)
	if code != 409 || conflict.Code != "conflict" || conflict.Existing != "https://example.com/mcp" {
		t.Fatalf("connect: %d %s", code, b)
	}
	if code, b := e.req("POST", "/api/clients/codex/connect", nil, nil); code != 409 || !strings.Contains(string(b), "not_installed") {
		t.Fatalf("codex: %d %s", code, b)
	}
	if code, _ := e.req("POST", "/api/clients/nope/connect", nil, nil); code != 404 {
		t.Fatalf("unknown: %d", code)
	}

	var res clients.Result
	e.ok("POST", "/api/clients/cursor/connect", map[string]bool{"replace": true}, &res)
	if !res.Changed || res.Status.State != clients.StateConnected || res.Backup == "" {
		t.Fatalf("replace: %+v", res)
	}
	a := e.lastAudit("client.connect")
	if a.Target != "cursor" || a.Detail != cfg || a.Actor != UserActor {
		t.Fatalf("audit = %+v", a)
	}
	e.ok("POST", "/api/clients/cursor/disconnect", nil, &res)
	if res.Status.State != clients.StateReady {
		t.Fatalf("disconnect: %+v", res)
	}
	if a := e.lastAudit("client.disconnect"); a.Target != "cursor" {
		t.Fatalf("audit = %+v", a)
	}
	if code, _ := e.req("GET", "/api/clients", nil, map[string]string{"X-Control-Token": ""}); code != 401 {
		t.Fatalf("no token: %d", code)
	}
}

func TestAPI_ClientsUnavailable(t *testing.T) {
	e := newAPIEnv(t)
	if code, _ := e.req("GET", "/api/clients", nil, nil); code != 503 {
		t.Fatalf("code = %d", code)
	}
}
