package control

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/furkanmeclis/pigeonhole/sidecar/internal/store"
)

// deviceRequest opens a pending device-flow request on the MCP listener side and returns
// its device code.
func (e *apiEnv) deviceRequest(name string) string {
	e.t.Helper()
	resp, err := http.PostForm(e.oauthSrv.URL+"/oauth/device", url.Values{"client_name": {name}})
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	var m map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&m)
	if resp.StatusCode != 200 {
		e.t.Fatalf("device start %d %v", resp.StatusCode, m)
	}
	return m["device_code"].(string)
}

type connectReqJSON struct {
	ID         string `json:"id"`
	Kind       string `json:"kind"`
	ClientName string `json:"client_name"`
	Code       string `json:"code"`
}

func TestAPI_ConnectRequestsApprove(t *testing.T) {
	e := newAPIEnv(t)
	ctx := context.Background()
	pr, _ := e.db.CreateProject(ctx, "P", "")
	arch, _ := e.db.CreateProject(ctx, "Old", "")
	_ = e.db.ArchiveProject(ctx, arch.ID)
	dc := e.deviceRequest("Claude Desktop")

	var list []connectReqJSON
	e.ok("GET", "/api/connect-requests", nil, &list)
	if len(list) != 1 || list[0].ClientName != "Claude Desktop" || list[0].Kind != "device" || list[0].Code == "" {
		t.Fatalf("list %+v", list)
	}
	id := list[0].ID
	for _, bad := range []map[string]any{
		{"name": "", "project_ids": []string{pr.ID}, "can_write": false},
		{"name": "x", "project_ids": []string{}, "can_write": false},
		{"name": "x", "project_ids": []string{arch.ID}, "can_write": false},
		// Reserved audit actors: an agent must not pass its actions off as the owner's.
		{"name": "kullanıcı", "project_ids": []string{pr.ID}, "can_write": false},
		{"name": " Anonymous ", "project_ids": []string{pr.ID}, "can_write": false},
		{"name": "SYSTEM", "project_ids": []string{pr.ID}, "can_write": false},
		{"name": "extension:transcribe", "project_ids": []string{pr.ID}, "can_write": false},
	} {
		if code, b := e.req("POST", "/api/connect-requests/"+id+"/approve", bad, nil); code != 400 {
			t.Fatalf("bad approve %v: %d %s", bad, code, b)
		}
	}
	var out struct {
		Agent agentJSON `json:"agent"`
	}
	e.ok("POST", "/api/connect-requests/"+id+"/approve", map[string]any{"name": "desktop", "project_ids": []string{pr.ID}, "can_write": true}, &out)
	if out.Agent.Name != "desktop" || !out.Agent.CanWrite || out.Agent.Auth != store.AuthDevice || out.Agent.Client != "Claude Desktop" {
		t.Fatalf("agent %+v", out.Agent)
	}
	if a := e.lastAudit("connect.approve"); a.Actor != UserActor || a.Target != out.Agent.ID || !strings.Contains(a.Detail, "Claude Desktop") {
		t.Fatalf("audit %+v", a)
	}
	if code, _ := e.req("POST", "/api/connect-requests/"+id+"/approve", map[string]any{"name": "x", "project_ids": []string{pr.ID}}, nil); code != http.StatusConflict {
		t.Fatalf("second approve: %d", code)
	}
	if code, _ := e.req("POST", "/api/connect-requests/nope/deny", nil, nil); code != http.StatusNotFound {
		t.Fatalf("deny unknown: %d", code)
	}
	// The client now gets tokens.
	resp, err := http.PostForm(e.oauthSrv.URL+"/oauth/token", url.Values{"grant_type": {"urn:ietf:params:oauth:grant-type:device_code"}, "device_code": {dc}})
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("token after approve: %d", resp.StatusCode)
	}
	var agents []agentJSON
	e.ok("GET", "/api/agents", nil, &agents)
	if len(agents) != 1 || agents[0].Auth != store.AuthDevice {
		t.Fatalf("agents %+v", agents)
	}
}

func TestAPI_ConnectRequestsDenyAndControlTokenRequired(t *testing.T) {
	e := newAPIEnv(t)
	e.deviceRequest("x")
	var list []connectReqJSON
	e.ok("GET", "/api/connect-requests", nil, &list)
	// Approval needs the control token.
	if code, _ := e.req("POST", "/api/connect-requests/"+list[0].ID+"/deny", nil, map[string]string{"X-Control-Token": ""}); code != 401 {
		t.Fatalf("deny without control token: %d", code)
	}
	e.ok("POST", "/api/connect-requests/"+list[0].ID+"/deny", nil, nil)
	if a := e.lastAudit("connect.deny"); a.Actor != UserActor || a.Target != list[0].ID {
		t.Fatalf("audit %+v", a)
	}
	e.ok("GET", "/api/connect-requests", nil, &list)
	if len(list) != 0 {
		t.Fatalf("still listed: %+v", list)
	}
}

func TestAPI_ConnectRequestsSSE(t *testing.T) {
	e := newAPIEnv(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	r, _ := http.NewRequestWithContext(ctx, "GET", e.srv.URL+"/api/events", nil)
	r.Header.Set("X-Control-Token", testToken)
	resp, err := http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	lines := make(chan string, 100)
	go func() {
		sc := bufio.NewScanner(resp.Body)
		for sc.Scan() {
			lines <- sc.Text()
		}
		close(lines)
	}()
	// The current list is sent on connect.
	waitFor(t, lines, "event: connect_requests")
	if d := waitFor(t, lines, "data: "); d != `data: {"requests":[]}` {
		t.Fatalf("initial %q", d)
	}
	e.deviceRequest("Codex")
	waitFor(t, lines, "event: connect_requests")
	if d := waitFor(t, lines, "data: "); !strings.Contains(d, `"client_name":"Codex"`) {
		t.Fatalf("pending %q", d)
	}
}
