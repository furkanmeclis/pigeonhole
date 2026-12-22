// Package peerproc names the local process on the other end of a loopback TCP connection:
// its executable, the app bundle it belongs to and how its code signature is anchored. The
// result is untrusted display information for the owner's approval dialog, never an
// authorization decision: the kernel names the process, but it can be any program the user
// runs, and a trusted program can be driven by an untrusted one.
//
// Known limitation: the result names the process that holds the connection's socket when it
// is looked up, not the one that opened it. A program can hand a connected socket to another
// (fork/exec with an inherited descriptor, or descriptor passing over a Unix socket) and close
// its own copy, so a signed app can be made to hold a connection some other program set up.
// The lookup refuses sockets held by several processes and is repeated after the signature
// checks, which narrows but does not close this.
package peerproc

import (
	"errors"
	"net"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
)

// Trust says how the peer's code signature is anchored.
type Trust string

const (
	// TrustDeveloperID: valid signature chaining to Apple with a Developer ID or Mac App
	// Store certificate; TeamID is the verified team.
	TrustDeveloperID Trust = "developer_id"
	// TrustAppleSystem: an Apple platform binary (part of macOS).
	TrustAppleSystem Trust = "apple_system"
	// TrustUntrusted: signed, but not by an Apple-anchored identity (ad-hoc, self-signed,
	// development certificate) or the signature is broken.
	TrustUntrusted Trust = "untrusted_signature"
	// TrustUnsigned: no code signature.
	TrustUnsigned Trust = "unsigned"
	// TrustUnknown: the signature could not be checked.
	TrustUnknown Trust = "unknown"
)

// Info describes a peer process. Zero value: unknown.
type Info struct {
	PID  int    `json:"pid,omitempty"`
	Path string `json:"path,omitempty"`
	// App is the enclosing .app bundle, if any (e.g. /Applications/Claude.app).
	App   string `json:"app,omitempty"`
	Trust Trust  `json:"trust"`
	// Signer is the leaf certificate summary; set only for TrustDeveloperID.
	Signer string `json:"signer,omitempty"`
	// TeamID is the verified team; set only for TrustDeveloperID.
	TeamID string `json:"team_id,omitempty"`
	// GenericTool: a shell, interpreter or network tool (bash, python3, osascript, curl…)
	// that runs whatever script it is given, so its signature says nothing about who asks.
	// Every Apple system binary outside /Applications and /System/Applications counts (see
	// genericFor): macOS ships many command-line tools that can be scripted.
	GenericTool bool `json:"generic_tool"`
}

// ErrUnknown means the peer could not be identified.
var ErrUnknown = errors.New("peer process unknown")

// sigCheck is the raw result of the signature checks (see classify).
type sigCheck struct {
	ok          bool // the code object was found and its signature read
	signed      bool // it has a signature (ad-hoc included)
	appleAnchor bool // satisfies "anchor apple"
	developerID bool // satisfies the Developer ID / Mac App Store requirement
	signer      string
	teamID      string
}

// classify maps the raw checks to a Trust, and keeps signer and team only for Developer ID.
func classify(c sigCheck) (Trust, string, string) {
	switch {
	case !c.ok:
		return TrustUnknown, "", ""
	case !c.signed:
		return TrustUnsigned, "", ""
	case c.appleAnchor:
		return TrustAppleSystem, "", ""
	case c.developerID && c.teamID != "":
		return TrustDeveloperID, c.signer, c.teamID
	default:
		return TrustUntrusted, "", ""
	}
}

var genericTools = map[string]bool{
	"sh": true, "bash": true, "zsh": true, "dash": true, "ksh": true, "tcsh": true, "csh": true,
	"fish": true, "osascript": true, "curl": true, "wget": true, "nc": true, "ncat": true,
	"swift": true, "php": true, "java": true, "deno": true, "bun": true, "pwsh": true,
}

// IsGenericTool reports whether path is a shell, interpreter or network tool by its name
// (versioned names included, e.g. python3.13, node22, lua5.4). It covers tools installed
// outside macOS (Homebrew, nvm, …); Apple's own command-line tools are covered by genericFor.
func IsGenericTool(path string) bool {
	b := strings.ToLower(filepath.Base(path))
	if genericTools[b] {
		return true
	}
	for _, p := range []string{"python", "perl", "ruby", "tclsh", "node", "lua", "php"} {
		if strings.HasPrefix(b, p) {
			return true
		}
	}
	return false
}

// genericFor decides Info.GenericTool: a known interpreter or tool by name, or any Apple
// system binary that is not an app in /Applications or /System/Applications (the CLI tools
// in /usr/bin, /bin, /usr/sbin, /usr/libexec, /System/Library/…, which can be scripted).
func genericFor(path string, trust Trust) bool {
	if IsGenericTool(path) {
		return true
	}
	if trust != TrustAppleSystem {
		return false
	}
	return !strings.HasPrefix(path, "/Applications/") && !strings.HasPrefix(path, "/System/Applications/")
}

// FromRequest identifies the process that opened r's connection (loopback only).
func FromRequest(r *http.Request) (Info, error) {
	la, ok := r.Context().Value(http.LocalAddrContextKey).(net.Addr)
	if !ok {
		return Info{}, ErrUnknown
	}
	lh, lp, err := net.SplitHostPort(la.String())
	if err != nil {
		return Info{}, ErrUnknown
	}
	rh, rp, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return Info{}, ErrUnknown
	}
	clientIP, serverIP := net.ParseIP(rh), net.ParseIP(lh)
	if clientIP == nil || serverIP == nil || !clientIP.IsLoopback() {
		return Info{}, ErrUnknown
	}
	server, err1 := strconv.Atoi(lp)
	client, err2 := strconv.Atoi(rp)
	if err1 != nil || err2 != nil {
		return Info{}, ErrUnknown
	}
	return identify(clientIP, client, serverIP, server)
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
