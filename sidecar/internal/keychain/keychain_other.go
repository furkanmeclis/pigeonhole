//go:build !(darwin && cgo)

package keychain

// System reports ErrUnsupported: the Keychain needs macOS and a cgo build.
func System() (Store, error) { return nil, ErrUnsupported }
