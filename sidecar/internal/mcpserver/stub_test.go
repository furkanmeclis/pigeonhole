package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rs/zerolog"
)

// The bridge moves a client from Stub to the real server without a new handshake by the
// client, so both must offer the same.
func TestStub_SameHandshakeAndTools(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	real := e.session(e.tokA, false)
	here, there := mcp.NewInMemoryTransports()
	if _, err := Stub(func() string { return "waiting" }).Connect(ctx, there, nil); err != nil {
		t.Fatal(err)
	}
	stub, err := mcp.NewClient(&mcp.Implementation{Name: "c", Version: "1"}, nil).Connect(ctx, here, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer stub.Close()
	desc := func(cs *mcp.ClientSession) string {
		tools, err := cs.ListTools(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		ir := cs.InitializeResult()
		b, _ := json.Marshal([]any{ir.ProtocolVersion, ir.Capabilities, ir.Instructions, tools.Tools})
		return string(b)
	}
	if a, b := desc(real), desc(stub); a != b {
		t.Fatalf("differs:\n%s\n%s", a, b)
	}
	for _, name := range []string{"hello", "list_projects", "send_message"} {
		r, err := stub.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: map[string]any{}})
		if err != nil || !r.IsError || r.Content[0].(*mcp.TextContent).Text != "waiting" {
			t.Fatalf("%s: %+v %v", name, r, err)
		}
	}
}

// A client that goes away during a call is not a fault of the tool.
func TestCancelledCallIsNotAnError(t *testing.T) {
	e := newEnv(t)
	var log bytes.Buffer
	_, s := NewServer(Deps{Store: e.db, Gate: e.gate, Hub: e.hub, Limiter: e.lim, Log: zerolog.New(&log).Level(zerolog.InfoLevel)})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	req := &mcp.CallToolRequest{Extra: &mcp.RequestExtra{TokenInfo: &auth.TokenInfo{Extra: map[string]any{"agent": e.agentA, "token": e.tokA}}}}
	_, _, err := tool(s, "list_projects", s.listProjects)(ctx, req, struct{}{})
	if err == nil || strings.Contains(log.String(), "tool failed") {
		t.Fatalf("err %v, log %s", err, log.String())
	}
	if a := e.lastAudit("agent-a", "list_projects"); a.Result != "error" || !strings.Contains(a.Detail, "cancelled") {
		t.Fatalf("audit %+v", a)
	}
}
