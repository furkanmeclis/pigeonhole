// Package keychain stores the stdio bridge's refresh token in the macOS login Keychain, or in
// the Windows Credential Manager (keychain_windows.go). On macOS the item is written and read
// by the same `pigeonholed` executable, so macOS does not prompt.
package keychain

import (
	"errors"
	"strings"
	"sync"
)

// Service is the Keychain service of the stdio bridge's connections. Each client has its own
// item: the account is ClientAccount(client name).
const Service = "app.pigeonhole.desktop.agent"

// ClientAccount is the Keychain account of one stdio client: "client:" + its name, lowercased
// with whitespace collapsed, so two clients never share (or overwrite) a connection.
func ClientAccount(clientName string) string {
	return clientPrefix + strings.ToLower(strings.Join(strings.Fields(clientName), " "))
}

// ErrNotFound means the service has no item.
var ErrNotFound = errors.New("keychain: item not found")

// ErrUnsupported means this platform has no Keychain.
var ErrUnsupported = errors.New("keychain: not supported on this platform")

// Store holds one secret per (service, account).
type Store interface {
	// Get returns the secret of (service, account) (ErrNotFound if none).
	Get(service, account string) (string, error)
	// Set creates or replaces the secret of (service, account); other accounts are untouched.
	Set(service, account, secret string) error
	// Delete removes (service, account) (no error if there is none).
	Delete(service, account string) error
	// Accounts lists the accounts that have an item in service.
	Accounts(service string) ([]string, error)
}

// clientPrefix starts every account written by ClientAccount.
const clientPrefix = "client:"

// DropLegacy deletes the service's items from before per-client accounts: early builds kept
// one item per service with the agent id as account and a bare refresh token as secret.
// Such a token can no longer be used and must not stay behind in the Keychain.
func DropLegacy(s Store, service string) error {
	accs, err := s.Accounts(service)
	if err != nil {
		return err
	}
	for _, a := range accs {
		if !strings.HasPrefix(a, clientPrefix) {
			if err := s.Delete(service, a); err != nil {
				return err
			}
		}
	}
	return nil
}

// Memory is an in-process Store (tests, and PIGEONHOLE_DEV_NO_KEYCHAIN=1).
type Memory struct {
	mu    sync.Mutex
	items map[[2]string]string
}

func (m *Memory) Get(service, account string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	v, ok := m.items[[2]string{service, account}]
	if !ok {
		return "", ErrNotFound
	}
	return v, nil
}

func (m *Memory) Set(service, account, secret string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.items == nil {
		m.items = map[[2]string]string{}
	}
	m.items[[2]string{service, account}] = secret
	return nil
}

func (m *Memory) Accounts(service string) ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []string
	for k := range m.items {
		if k[0] == service {
			out = append(out, k[1])
		}
	}
	return out, nil
}

func (m *Memory) Delete(service, account string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.items, [2]string{service, account})
	return nil
}
