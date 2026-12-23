//go:build !darwin && !linux && !windows

package stdioauth

import "context"

// lockFile is a no-op where flock is not available: refreshes are then only serialized
// within one process.
func lockFile(context.Context, string) (func(), error) { return func() {}, nil }
