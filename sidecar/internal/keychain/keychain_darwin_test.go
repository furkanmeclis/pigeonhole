//go:build darwin && cgo

package keychain

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"testing"
)

// TestSystem_RoundTrip writes, reads and deletes a throwaway item under a test-only service
// name in the login Keychain. It never touches Service or any other app item. Skipped with
// PIGEONHOLE_SKIP_KEYCHAIN_TEST=1 (e.g. a locked keychain on CI).
func TestSystem_RoundTrip(t *testing.T) {
	if os.Getenv("PIGEONHOLE_SKIP_KEYCHAIN_TEST") == "1" {
		t.Skip("PIGEONHOLE_SKIP_KEYCHAIN_TEST=1")
	}
	var b [8]byte
	_, _ = rand.Read(b[:])
	svc := "app.pigeonhole.test." + hex.EncodeToString(b[:])
	if svc == Service {
		t.Fatal("test must not use the real service")
	}
	kc, err := System()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = kc.Delete(svc) })
	if _, _, err := kc.Get(svc); !errors.Is(err, ErrNotFound) {
		t.Skipf("keychain not usable here: %v", err)
	}
	if err := kc.Set(svc, "agent-1", "phr_first"); err != nil {
		t.Skipf("keychain not writable here: %v", err)
	}
	if err := kc.Set(svc, "agent-2", "phr_second"); err != nil {
		t.Fatal(err)
	}
	acc, sec, err := kc.Get(svc)
	if err != nil || acc != "agent-2" || sec != "phr_second" {
		t.Fatalf("get: %q %q %v", acc, sec, err)
	}
	if err := kc.Delete(svc); err != nil {
		t.Fatal(err)
	}
	if _, _, err := kc.Get(svc); !errors.Is(err, ErrNotFound) {
		t.Fatalf("after delete: %v", err)
	}
}
