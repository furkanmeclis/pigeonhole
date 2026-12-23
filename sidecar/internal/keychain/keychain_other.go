//go:build !(darwin && cgo) && !windows

package keychain

// System reports ErrUnsupported: the system store needs macOS (with cgo) or Windows.
func System() (Store, error) { return nil, ErrUnsupported }
