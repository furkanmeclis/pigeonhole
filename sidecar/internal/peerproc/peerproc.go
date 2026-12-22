// Package peerproc names the local process on the other end of a loopback TCP connection:
// its executable, the app bundle it belongs to and who signed it. The result is untrusted
// display information for the owner's approval dialog, never an authorization decision: a
// process can lie about nothing here, but it can be any process the user runs.
package peerproc

import (
	"errors"
	"net"
	"net/http"
	"strconv"
	"strings"
)

// Info describes a peer process. Zero value: unknown.
type Info struct {
	PID  int    `json:"pid,omitempty"`
	Path string `json:"path,omitempty"`
	// App is the enclosing .app bundle, if any (e.g. /Applications/Claude.app).
	App string `json:"app,omitempty"`
	// Signer is the leaf certificate summary, e.g. "Developer ID Application: Anthropic PBC
	// (Q6L2SF6YDW)"; empty when unsigned or ad-hoc signed.
	Signer string `json:"signer,omitempty"`
	TeamID string `json:"team_id,omitempty"`
	// Identifier is the code-signing identifier (e.g. com.anthropic.claudefordesktop).
	Identifier string `json:"identifier,omitempty"`
	// Signed: the code has a valid signature from an identified developer (team id).
	Signed bool `json:"signed"`
}

// ErrUnknown means the peer could not be identified.
var ErrUnknown = errors.New("peer process unknown")

// FromRequest identifies the process that opened r's connection (loopback only).
func FromRequest(r *http.Request) (Info, error) {
	la, ok := r.Context().Value(http.LocalAddrContextKey).(net.Addr)
	if !ok {
		return Info{}, ErrUnknown
	}
	_, lp, err := net.SplitHostPort(la.String())
	if err != nil {
		return Info{}, ErrUnknown
	}
	rh, rp, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil || !net.ParseIP(rh).IsLoopback() {
		return Info{}, ErrUnknown
	}
	server, err1 := strconv.Atoi(lp)
	client, err2 := strconv.Atoi(rp)
	if err1 != nil || err2 != nil {
		return Info{}, ErrUnknown
	}
	return identify(client, server)
}

// appBundle returns the outermost .app bundle that contains path ("" if none).
func appBundle(path string) string {
	// Outermost: helpers live in Foo.app/Contents/Frameworks/Bar.app.
	i := strings.Index(path, ".app/")
	if i < 0 {
		return ""
	}
	return path[:i+len(".app")]
}
