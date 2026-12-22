package mcpserver

import (
	"context"
	"testing"
	"time"
)

func TestExpiredAgentRefusedMidSession(t *testing.T) {
	e := newEnv(t)
	cs := e.session(e.tokA, true)
	past := time.Now().Add(-time.Second)
	if err := e.db.SetAgentExpiry(context.Background(), e.agentA.ID, &past); err != nil {
		t.Fatal(err)
	}
	if r, err := e.callErr(cs, "list_projects", nil); err == nil && !r.IsError {
		t.Fatal("expired agent still served")
	}
	if _, err := e.connect(e.tokA); err == nil {
		t.Fatal("expired agent can connect")
	}
}
