//go:build !darwin && !windows

package transcribe

// RAMBytes is 0 (unknown) off macOS and Windows, the platforms Pigeonhole ships for; this
// keeps the package building and testable elsewhere.
func RAMBytes() uint64 { return 0 }
