//go:build !windows

package peerproc

import "testing"

func checkSelfWindows(t *testing.T, _ Info, _ error) { t.Helper() }
