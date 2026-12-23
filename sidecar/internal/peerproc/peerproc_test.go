package peerproc

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestAppBundle(t *testing.T) {
	for in, want := range map[string]string{
		"/Applications/Claude.app/Contents/MacOS/Claude":                                              "/Applications/Claude.app",
		"/Applications/Claude.app/Contents/Frameworks/Claude Helper.app/Contents/MacOS/Claude Helper": "/Applications/Claude.app",
		"/opt/homebrew/bin/codex": "",
	} {
		if got := appBundle(in); got != want {
			t.Errorf("%s: %q", in, got)
		}
	}
}

func TestClassify(t *testing.T) {
	for _, c := range []struct {
		in           sigCheck
		want         Trust
		signer, team string
	}{
		{sigCheck{}, TrustUnknown, "", ""},
		{sigCheck{ok: true}, TrustUnsigned, "", ""},
		{sigCheck{ok: true, signed: true}, TrustUntrusted, "", ""},
		// A self-signed certificate can claim any name: never shown.
		{sigCheck{ok: true, signed: true, signer: "Developer ID Application: Anthropic PBC (X)", teamID: "X"}, TrustUntrusted, "", ""},
		{sigCheck{ok: true, signed: true, appleAnchor: true, signer: "Software Signing"}, TrustAppleSystem, "", ""},
		{sigCheck{ok: true, signed: true, developerID: true, signer: "Developer ID Application: A (T)", teamID: "T"}, TrustDeveloperID, "Developer ID Application: A (T)", "T"},
		{sigCheck{ok: true, signed: true, developerID: true}, TrustUntrusted, "", ""}, // no team id
	} {
		got, s, tm := classify(c.in)
		if got != c.want || s != c.signer || tm != c.team {
			t.Errorf("%+v: %s %q %q", c.in, got, s, tm)
		}
	}
}

func TestIsGenericTool(t *testing.T) {
	for _, p := range []string{"/bin/sh", "/bin/zsh", "/usr/bin/python3", "/opt/homebrew/bin/python3.13", "/usr/bin/perl5.34", "/usr/bin/osascript", "/usr/bin/curl", "/usr/local/bin/node", "/usr/bin/ruby", "/usr/bin/tclsh8.6", "/usr/bin/nc",
		"/opt/homebrew/bin/deno", "/Users/x/.bun/bin/bun", "/opt/homebrew/bin/lua5.4", "/usr/local/bin/luajit", "/usr/local/bin/pwsh", "/Users/x/.nvm/versions/node/v22/bin/node22", "/opt/homebrew/bin/nodejs"} {
		if !IsGenericTool(p) {
			t.Errorf("%s not generic", p)
		}
	}
	for _, p := range []string{"/Applications/Claude.app/Contents/MacOS/Claude", "/opt/homebrew/bin/codex", "/usr/local/bin/pigeonholed", "/usr/bin/shasum"} {
		if IsGenericTool(p) {
			t.Errorf("%s generic", p)
		}
	}
}

func TestGenericFor(t *testing.T) {
	for _, c := range []struct {
		path  string
		trust Trust
		want  bool
	}{
		// Apple command-line tools are system tools wherever they live outside the app folders.
		{"/usr/bin/shasum", TrustAppleSystem, true},
		{"/bin/cat", TrustAppleSystem, true},
		{"/usr/sbin/networksetup", TrustAppleSystem, true},
		{"/usr/libexec/PlistBuddy", TrustAppleSystem, true},
		{"/System/Library/CoreServices/Finder.app/Contents/MacOS/Finder", TrustAppleSystem, true},
		{"/System/Applications/Utilities/Terminal.app/Contents/MacOS/Terminal", TrustAppleSystem, false},
		{"/Applications/Safari.app/Contents/MacOS/Safari", TrustAppleSystem, false},
		// Non-Apple binaries: only interpreters and tools by name.
		{"/opt/homebrew/bin/python3.13", TrustUntrusted, true},
		{"/opt/homebrew/bin/codex", TrustDeveloperID, false},
		{"/usr/bin/shasum", TrustUnknown, false},
		{"/Applications/Claude.app/Contents/MacOS/Claude", TrustDeveloperID, false},
	} {
		if got := genericFor(c.path, c.trust); got != c.want {
			t.Errorf("%s (%s): %v", c.path, c.trust, got)
		}
	}
}

// The test process connects to its own server: the peer is this test binary.
func TestFromRequest_Self(t *testing.T) {
	var got Info
	var gerr error
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got, gerr = FromRequest(r)
	}))
	defer srv.Close()
	resp, err := http.Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	switch runtime.GOOS {
	case "darwin":
	case "windows":
		checkSelfWindows(t, got, gerr)
		return
	default:
		if gerr == nil {
			t.Fatal("expected unknown off macOS and Windows")
		}
		return
	}
	if gerr != nil {
		t.Fatalf("identify self: %v", gerr)
	}
	exe, _ := os.Executable()
	exe, _ = filepath.EvalSymlinks(exe)
	if got.PID != os.Getpid() || got.Path != exe {
		t.Fatalf("got %+v, want pid %d path %s", got, os.Getpid(), exe)
	}
	// go test binaries are ad-hoc signed by the linker on Apple silicon; on Intel they may
	// be unsigned.
	if (got.Trust != TrustUntrusted && got.Trust != TrustUnsigned) || got.Signer != "" {
		t.Fatalf("trust %+v", got)
	}
}

func TestFromRequest_NonLoopback(t *testing.T) {
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = "192.0.2.1:1234"
	if _, err := FromRequest(r); err == nil {
		t.Fatal("non-loopback identified")
	}
}

func TestClassifyWindows(t *testing.T) {
	const root = `C:\Windows`
	for _, c := range []struct {
		in     winSigCheck
		path   string
		want   Trust
		signer string
	}{
		{winSigCheck{}, `C:\x.exe`, TrustUnknown, ""},
		{winSigCheck{ok: true}, `C:\x.exe`, TrustUnsigned, ""},
		{winSigCheck{ok: true, signed: true, signer: "Microsoft Windows"}, `C:\Windows\System32\cmd.exe`, TrustUntrusted, ""},
		{winSigCheck{ok: true, signed: true, trusted: true, signer: "Microsoft Windows"}, `c:\windows\system32\cmd.exe`, TrustOSSystem, ""},
		// Windows-signed, but copied elsewhere: a verified publisher, not part of Windows.
		{winSigCheck{ok: true, signed: true, trusted: true, signer: "Microsoft Windows"}, `C:\Users\x\cmd.exe`, TrustVerifiedPublisher, "Microsoft Windows"},
		{winSigCheck{ok: true, signed: true, trusted: true, signer: "Microsoft Windows"}, `C:\WindowsApps\cmd.exe`, TrustVerifiedPublisher, "Microsoft Windows"},
		{winSigCheck{ok: true, signed: true, trusted: true, signer: "Anthropic, PBC"}, `C:\Users\x\AppData\Local\AnthropicClaude\claude.exe`, TrustVerifiedPublisher, "Anthropic, PBC"},
		{winSigCheck{ok: true, signed: true, trusted: true}, `C:\x.exe`, TrustUnknown, ""},
	} {
		got, s := classifyWindows(c.in, c.path, root)
		if got != c.want || s != c.signer {
			t.Errorf("%+v %s: %s %q", c.in, c.path, got, s)
		}
	}
}

func TestGeneric_Windows(t *testing.T) {
	for _, p := range []string{`C:\Windows\System32\WindowsPowerShell\v1.0\powershell.exe`, `C:\Program Files\PowerShell\7\pwsh.exe`,
		`C:\Windows\System32\cmd.exe`, `C:\Windows\System32\CScript.exe`, `C:\Windows\System32\mshta.exe`, `C:\Windows\System32\rundll32.exe`,
		`C:\Windows\System32\curl.exe`, `C:\Users\x\AppData\Local\Programs\Python\Python313\python.exe`, `C:\Program Files\nodejs\node.exe`,
		`C:\Program Files\Git\bin\bash.exe`, `C:\Windows\System32\wsl.exe`} {
		if !IsGenericTool(p) {
			t.Errorf("%s not generic", p)
		}
	}
	if IsGenericTool(`C:\Users\x\AppData\Local\AnthropicClaude\claude.exe`) {
		t.Error("claude.exe generic")
	}
	if !genericFor(`C:\Windows\System32\certutil.exe`, TrustOSSystem) {
		t.Error("Windows system binary not generic")
	}
	if genericFor(`C:\Program Files\Codex\codex.exe`, TrustVerifiedPublisher) {
		t.Error("verified publisher app generic")
	}
}
