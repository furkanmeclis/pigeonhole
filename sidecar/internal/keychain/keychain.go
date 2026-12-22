// Package keychain stores the stdio bridge's refresh token in the macOS login Keychain. The
// item is written and read by the same `pigeonholed` executable, so macOS does not prompt.
package keychain

import (
	"errors"
	"sync"
)

// Service is the Keychain service of the stdio bridge's refresh token; the account is the
// agent id.
const Service = "app.pigeonhole.desktop.agent"

// ErrNotFound means the service has no item.
var ErrNotFound = errors.New("keychain: item not found")

// ErrUnsupported means this platform has no Keychain.
var ErrUnsupported = errors.New("keychain: not supported on this platform")

// Store holds one secret per service.
type Store interface {
	// Get returns the account and secret of the service's item (ErrNotFound if none).
	Get(service string) (account, secret string, err error)
	// Set replaces every item of the service with (account, secret).
	Set(service, account, secret string) error
	// Delete removes every item of the service (no error if there is none).
	Delete(service string) error
}

// Memory is an in-process Store (tests, and PIGEONHOLE_DEV_NO_KEYCHAIN=1).
type Memory struct {
	mu    sync.Mutex
	items map[string][2]string
}

func (m *Memory) Get(service string) (string, string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	it, ok := m.items[service]
	if !ok {
		return "", "", ErrNotFound
	}
	return it[0], it[1], nil
}

func (m *Memory) Set(service, account, secret string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.items == nil {
		m.items = map[string][2]string{}
	}
	m.items[service] = [2]string{account, secret}
	return nil
}

func (m *Memory) Delete(service string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.items, service)
	return nil
}
