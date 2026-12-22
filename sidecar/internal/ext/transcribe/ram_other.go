//go:build !darwin

package transcribe

// RAMBytes is 0 (unknown) off macOS; Pigeonhole only ships for macOS, this keeps the package
// building and testable elsewhere.
func RAMBytes() uint64 { return 0 }
