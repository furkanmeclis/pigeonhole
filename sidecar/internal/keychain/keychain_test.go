package keychain

import (
	"errors"
	"testing"
)

func TestClientAccount(t *testing.T) {
	if a := ClientAccount("  Claude   Desktop "); a != "client:claude desktop" {
		t.Fatalf("%q", a)
	}
	if ClientAccount("Claude Desktop") == ClientAccount("Cursor") {
		t.Fatal("clients share an account")
	}
}

func TestMemory_PerAccount(t *testing.T) {
	m := &Memory{}
	_ = m.Set("s", "a", "1")
	_ = m.Set("s", "b", "2")
	_ = m.Set("s", "a", "3")
	if v, _ := m.Get("s", "a"); v != "3" {
		t.Fatal(v)
	}
	if v, _ := m.Get("s", "b"); v != "2" {
		t.Fatal(v)
	}
	_ = m.Delete("s", "a")
	if _, err := m.Get("s", "a"); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	if _, err := m.Get("s", "b"); err != nil {
		t.Fatal(err)
	}
}

func TestDropLegacy(t *testing.T) {
	m := &Memory{}
	_ = m.Set("s", "agt_123", "phr_old") // pre per-client item: account = agent id
	_ = m.Set("s", ClientAccount("Claude Desktop"), `{"agent_id":"a","refresh_token":"r"}`)
	_ = m.Set("other", "agt_123", "keep")
	if err := DropLegacy(m, "s"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Get("s", "agt_123"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("legacy item kept: %v", err)
	}
	if _, err := m.Get("s", ClientAccount("Claude Desktop")); err != nil {
		t.Fatalf("client item dropped: %v", err)
	}
	if _, err := m.Get("other", "agt_123"); err != nil {
		t.Fatalf("other service touched: %v", err)
	}
}
