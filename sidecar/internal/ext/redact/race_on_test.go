//go:build race

package redact

// The race detector slows the matcher several times over.
const raceSlowdown = 5
