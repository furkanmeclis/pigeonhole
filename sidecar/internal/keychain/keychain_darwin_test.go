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
// name in the login Keychain. It never touches Service or any other app item. Opt-in: it
// runs only with PIGEONHOLE_KEYCHAIN_TEST=1, since it may make macOS ask for Keychain access
// and a CI runner's login keychain is not interactive.
func TestSystem_RoundTrip(t *testing.T) {
	if os.Getenv("PIGEONHOLE_KEYCHAIN_TEST") != "1" {
		t.Skip("set PIGEONHOLE_KEYCHAIN_TEST=1 to run the login Keychain round trip")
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
	a1, a2 := ClientAccount("Claude Desktop"), ClientAccount("Other App")
	t.Cleanup(func() { _ = kc.Delete(svc, a1); _ = kc.Delete(svc, a2); _ = kc.Delete(svc, "agt_legacy") })
	if _, err := kc.Get(svc, a1); !errors.Is(err, ErrNotFound) {
		t.Skipf("keychain not usable here: %v", err)
	}
	if err := kc.Set(svc, a1, "phr_first"); err != nil {
		t.Skipf("keychain not writable here: %v", err)
	}
	if err := kc.Set(svc, a2, "phr_other"); err != nil {
		t.Fatal(err)
	}
	// Update in place.
	if err := kc.Set(svc, a1, "phr_second"); err != nil {
		t.Fatal(err)
	}
	if sec, err := kc.Get(svc, a1); err != nil || sec != "phr_second" {
		t.Fatalf("get a1: %q %v", sec, err)
	}
	if sec, err := kc.Get(svc, a2); err != nil || sec != "phr_other" {
		t.Fatalf("get a2: %q %v", sec, err)
	}
	// A legacy single-slot item (account = agent id) is listed and dropped; client items stay.
	if err := kc.Set(svc, "agt_legacy", "phr_legacy"); err != nil {
		t.Fatal(err)
	}
	accs, err := kc.Accounts(svc)
	if err != nil || len(accs) != 3 {
		t.Fatalf("accounts: %v %v", accs, err)
	}
	if err := DropLegacy(kc, svc); err != nil {
		t.Fatal(err)
	}
	if _, err := kc.Get(svc, "agt_legacy"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("legacy kept: %v", err)
	}
	if accs, _ := kc.Accounts(svc); len(accs) != 2 {
		t.Fatalf("after drop: %v", accs)
	}
	if err := kc.Delete(svc, a1); err != nil {
		t.Fatal(err)
	}
	if _, err := kc.Get(svc, a1); !errors.Is(err, ErrNotFound) {
		t.Fatalf("after delete: %v", err)
	}
	if _, err := kc.Get(svc, a2); err != nil {
		t.Fatalf("delete touched the other account: %v", err)
	}
	if err := kc.Delete(svc, a1); err != nil {
		t.Fatalf("delete missing: %v", err)
	}
}
