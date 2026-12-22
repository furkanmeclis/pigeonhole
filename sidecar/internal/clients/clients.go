// Package clients finds the AI clients installed for this user (Claude Code, Claude Desktop,
// Codex, Cursor, OpenCode) and adds or removes Pigeonhole in their MCP configuration.
//
// Every edit backs the file up first (KeepBackups copies), writes atomically, keeps every
// other key and refuses links and files owned by someone else. No secret is ever written:
// HTTP clients sign in with OAuth and Claude Desktop runs the stdio bridge, which asks the
// owner for approval and keeps its connection in the Keychain / Credential Manager.
package clients

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"time"

	toml "github.com/pelletier/go-toml/v2"
)

// EntryName is the server name Pigeonhole is registered under in every client.
const EntryName = "pigeonhole"

// States of a client.
const (
	StateNotInstalled = "not_installed"
	StateReady        = "ready"     // installed, no Pigeonhole entry
	StateConnected    = "connected" // the entry points to this Pigeonhole
	StateOutdated     = "outdated"  // a Pigeonhole entry with an old port, path or form
	StateConflict     = "conflict"  // another server is registered as "pigeonhole"
	StateError        = "error"     // the config cannot be read or is not valid
)

var (
	// ErrUnknown: no such client id.
	ErrUnknown = errors.New("unknown client")
	// ErrNotInstalled: the client was not found on this computer.
	ErrNotInstalled = errors.New("this client is not installed")
	// ErrConfig: the config file cannot be read or edited safely (malformed, comments, …).
	ErrConfig = errors.New("config file")
)

// ConflictError: a different server is registered under EntryName.
type ConflictError struct{ Existing string }

func (e *ConflictError) Error() string {
	return fmt.Sprintf("another server is already registered as %q (%s)", EntryName, e.Existing)
}

// Target is this Pigeonhole: what a connected entry must point to.
type Target struct {
	MCPURL     string // http://127.0.0.1:<port>/mcp
	BridgePath string // absolute path of pigeonholed (the stdio bridge)
}

// Env is where clients are looked for. DefaultEnv is the real user environment.
type Env struct {
	Home     string
	GOOS     string
	Getenv   func(string) string
	LookPath func(string) (string, error)
	Now      func() time.Time
	// AppDirs are searched for macOS app bundles (/Applications, ~/Applications).
	AppDirs []string
	// BinDirs are searched for CLIs in addition to PATH: an app started from Finder gets a
	// minimal PATH without Homebrew or npm.
	BinDirs []string
}

// DefaultEnv is the current user's environment.
func DefaultEnv() (Env, error) {
	h, err := os.UserHomeDir()
	if err != nil || h == "" || !filepath.IsAbs(h) {
		return Env{}, errors.New("cannot determine the home directory")
	}
	e := Env{Home: h, GOOS: runtime.GOOS, Getenv: os.Getenv, LookPath: exec.LookPath, Now: time.Now}
	switch runtime.GOOS {
	case "darwin":
		e.AppDirs = []string{"/Applications", filepath.Join(h, "Applications")}
		e.BinDirs = []string{"/opt/homebrew/bin", "/usr/local/bin", filepath.Join(h, ".local", "bin"), filepath.Join(h, ".npm-global", "bin"), filepath.Join(h, ".bun", "bin")}
	case "windows":
		if a := os.Getenv("APPDATA"); a != "" {
			e.BinDirs = append(e.BinDirs, filepath.Join(a, "npm"))
		}
		e.BinDirs = append(e.BinDirs, filepath.Join(h, ".local", "bin"), filepath.Join(h, ".bun", "bin"))
	default:
		e.BinDirs = []string{"/usr/local/bin", filepath.Join(h, ".local", "bin"), filepath.Join(h, ".npm-global", "bin"), filepath.Join(h, ".bun", "bin")}
	}
	return e, nil
}

func (e Env) env(k string) string {
	if e.Getenv == nil {
		return ""
	}
	return e.Getenv(k)
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

func isDir(p string) bool { fi, err := os.Stat(p); return err == nil && fi.IsDir() }

// hasBin reports whether a CLI is on PATH or in one of the extra directories.
func (e Env) hasBin(name string, extra ...string) bool {
	if e.LookPath != nil {
		if _, err := e.LookPath(name); err == nil {
			return true
		}
	}
	names := []string{name}
	if e.GOOS == "windows" {
		names = []string{name + ".exe", name + ".cmd"}
	}
	for _, d := range append(append([]string{}, e.BinDirs...), extra...) {
		for _, n := range names {
			if fi, err := os.Stat(filepath.Join(d, n)); err == nil && !fi.IsDir() {
				return true
			}
		}
	}
	return false
}

func (e Env) hasApp(bundle string) bool {
	for _, d := range e.AppDirs {
		if isDir(filepath.Join(d, bundle)) {
			return true
		}
	}
	return false
}

type format int

const (
	fmtJSON  format = iota
	fmtJSONC        // JSON with comments and trailing commas
	fmtTOML
)

type client struct {
	id, name  string
	transport string // "http" or "stdio"
	// config is the config file and its format.
	config    func(Env) (string, format)
	installed func(Env) bool
	// paths returns where the entry is written and every place it may already be (the
	// write path first). data is the current file.
	paths   func(data []byte, f format) (write []string, read [][]string)
	desired func(Target) map[string]any
}

func fixed(p ...string) func([]byte, format) ([]string, [][]string) {
	return func([]byte, format) ([]string, [][]string) { return p, [][]string{p} }
}

func claudeDesktopConfig(e Env) (string, format) {
	switch e.GOOS {
	case "darwin":
		return filepath.Join(e.Home, "Library", "Application Support", "Claude", "claude_desktop_config.json"), fmtJSON
	case "windows":
		appdata := e.env("APPDATA")
		if appdata == "" {
			appdata = filepath.Join(e.Home, "AppData", "Roaming")
		}
		std := filepath.Join(appdata, "Claude", "claude_desktop_config.json")
		if exists(std) {
			return std, fmtJSON
		}
		// The Microsoft Store (MSIX) build keeps its AppData in the package's LocalCache.
		if la := e.env("LOCALAPPDATA"); la != "" {
			m, _ := filepath.Glob(filepath.Join(la, "Packages", "Claude_*", "LocalCache", "Roaming", "Claude", "claude_desktop_config.json"))
			if len(m) == 1 {
				return m[0], fmtJSON
			}
		}
		return std, fmtJSON
	default:
		base := e.env("XDG_CONFIG_HOME")
		if base == "" {
			base = filepath.Join(e.Home, ".config")
		}
		return filepath.Join(base, "Claude", "claude_desktop_config.json"), fmtJSON
	}
}

func codexHome(e Env) string {
	if h := e.env("CODEX_HOME"); h != "" && filepath.IsAbs(h) {
		return h
	}
	return filepath.Join(e.Home, ".codex")
}

func opencodeDir(e Env) string {
	base := e.env("XDG_CONFIG_HOME")
	if base == "" || !filepath.IsAbs(base) {
		base = filepath.Join(e.Home, ".config")
	}
	return filepath.Join(base, "opencode")
}

var registry = []client{
	{
		id: "claude-code", name: "Claude Code", transport: "http",
		config: func(e Env) (string, format) { return filepath.Join(e.Home, ".claude.json"), fmtJSON },
		installed: func(e Env) bool {
			return exists(filepath.Join(e.Home, ".claude.json")) || isDir(filepath.Join(e.Home, ".claude")) ||
				e.hasBin("claude", filepath.Join(e.Home, ".claude", "local"))
		},
		// User scope: the top-level mcpServers (what `claude mcp add --scope user` writes).
		paths:   fixed("mcpServers", EntryName),
		desired: func(t Target) map[string]any { return map[string]any{"type": "http", "url": t.MCPURL} },
	},
	{
		id: "claude-desktop", name: "Claude Desktop", transport: "stdio",
		config: claudeDesktopConfig,
		installed: func(e Env) bool {
			p, _ := claudeDesktopConfig(e)
			if isDir(filepath.Dir(p)) || e.hasApp("Claude.app") {
				return true
			}
			if e.GOOS == "windows" {
				if la := e.env("LOCALAPPDATA"); la != "" {
					m, _ := filepath.Glob(filepath.Join(la, "Packages", "Claude_*"))
					return isDir(filepath.Join(la, "AnthropicClaude")) || len(m) > 0
				}
			}
			return false
		},
		paths: fixed("mcpServers", EntryName),
		// Claude Desktop only reaches remote servers over https from Anthropic's cloud, so it
		// starts the stdio bridge, which asks for approval and keeps its own credential.
		desired: func(t Target) map[string]any {
			return map[string]any{"command": t.BridgePath, "args": []any{"mcp-stdio", "--client-name", "Claude Desktop"}}
		},
	},
	{
		id: "codex", name: "Codex", transport: "http",
		config: func(e Env) (string, format) { return filepath.Join(codexHome(e), "config.toml"), fmtTOML },
		installed: func(e Env) bool {
			return isDir(codexHome(e)) || e.hasBin("codex")
		},
		paths: fixed("mcp_servers", EntryName),
		// Streamable HTTP; `codex mcp login pigeonhole` signs in with OAuth.
		desired: func(t Target) map[string]any { return map[string]any{"url": t.MCPURL} },
	},
	{
		id: "cursor", name: "Cursor", transport: "http",
		config: func(e Env) (string, format) { return filepath.Join(e.Home, ".cursor", "mcp.json"), fmtJSONC },
		installed: func(e Env) bool {
			if isDir(filepath.Join(e.Home, ".cursor")) || e.hasApp("Cursor.app") {
				return true
			}
			la := e.env("LOCALAPPDATA")
			return e.GOOS == "windows" && la != "" && isDir(filepath.Join(la, "Programs", "cursor"))
		},
		paths:   fixed("mcpServers", EntryName),
		desired: func(t Target) map[string]any { return map[string]any{"url": t.MCPURL} },
	},
	{
		id: "opencode", name: "OpenCode", transport: "http",
		config: func(e Env) (string, format) {
			d := opencodeDir(e)
			if p := filepath.Join(d, "opencode.jsonc"); exists(p) {
				return p, fmtJSONC
			}
			return filepath.Join(d, "opencode.json"), fmtJSONC
		},
		installed: func(e Env) bool {
			return isDir(opencodeDir(e)) || e.hasBin("opencode", filepath.Join(e.Home, ".opencode", "bin"))
		},
		// Current OpenCode reads servers from "mcp.servers"; older releases (and the
		// deprecated form current ones still accept) from "mcp.<name>". Write the new form
		// only when the file already uses it.
		paths: func(data []byte, f format) ([]string, [][]string) {
			legacy := []string{"mcp", EntryName}
			modern := []string{"mcp", "servers", EntryName}
			write := legacy
			if d, root, err := parseJSONDoc(data, true); err == nil {
				if _, ok, _ := d.lookup(root, []string{"mcp", "servers"}); ok {
					write = modern
				}
			}
			if reflect.DeepEqual(write, modern) {
				return modern, [][]string{modern, legacy}
			}
			return legacy, [][]string{legacy, modern}
		},
		desired: func(t Target) map[string]any { return map[string]any{"type": "remote", "url": t.MCPURL} },
	},
}

func find(id string) (client, bool) {
	for _, c := range registry {
		if c.id == id {
			return c, true
		}
	}
	return client{}, false
}

// IDs lists the supported client ids in display order.
func IDs() []string {
	out := make([]string, len(registry))
	for i, c := range registry {
		out[i] = c.id
	}
	return out
}

// Status is one client as the UI shows it.
type Status struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Installed  bool   `json:"installed"`
	ConfigPath string `json:"config_path"`
	Transport  string `json:"transport"`
	State      string `json:"state"`
	// Existing is the URL or command of an outdated or conflicting entry.
	Existing string `json:"existing,omitempty"`
	Error    string `json:"error,omitempty"`
}

// Result is the outcome of Connect or Disconnect.
type Result struct {
	Status  Status `json:"client"`
	Changed bool   `json:"changed"`
	Backup  string `json:"backup,omitempty"`
}

// Manager serializes edits.
type Manager struct {
	Env Env
	mu  sync.Mutex
}

// readEntry finds the existing entry (nil when absent) and the path it was found at.
func readEntry(c client, data []byte, f format) (map[string]any, []string, error) {
	_, read := c.paths(data, f)
	if f == fmtTOML {
		for _, p := range read {
			t, err := tomlGet(data, p)
			if err != nil {
				return nil, nil, err
			}
			if t != nil {
				return t, p, nil
			}
		}
		return nil, nil, nil
	}
	d, root, err := parseJSONDoc(data, f == fmtJSONC)
	if err != nil {
		return nil, nil, err
	}
	for _, p := range read {
		raw, ok, err := d.lookup(root, p)
		if err != nil {
			return nil, nil, err
		}
		if !ok {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal(stripComments(raw, d), &m); err != nil || m == nil {
			// Something that is not an object: certainly not ours.
			return map[string]any{}, p, nil
		}
		return m, p, nil
	}
	return nil, nil, nil
}

// stripComments removes comments inside raw (a slice of d.src) for json.Unmarshal.
func stripComments(raw []byte, d *jsonDoc) []byte {
	if !d.comments {
		return raw
	}
	sub := &jsonDoc{src: raw, comments: true}
	end, err := sub.value(0)
	if err != nil || end != len(raw) || len(sub.spans) == 0 {
		return raw
	}
	var b bytes.Buffer
	prev := 0
	for _, sp := range sub.spans {
		b.Write(raw[prev:sp[0]])
		prev = sp[1]
	}
	b.Write(raw[prev:])
	// Trailing commas are not JSON either: drop ",}" and ",]".
	out := b.Bytes()
	var r []byte
	for i := 0; i < len(out); i++ {
		if out[i] == ',' {
			j := i + 1
			for j < len(out) && (out[j] == ' ' || out[j] == '\t' || out[j] == '\n' || out[j] == '\r') {
				j++
			}
			if j < len(out) && (out[j] == '}' || out[j] == ']') {
				continue
			}
		}
		r = append(r, out[i])
	}
	return r
}

func str(v any) string { s, _ := v.(string); return s }

func strs(v any) []string {
	a, _ := v.([]any)
	var out []string
	for _, x := range a {
		out = append(out, str(x))
	}
	return out
}

func samePath(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	a, b = filepath.Clean(a), filepath.Clean(b)
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

// classify an existing entry: ours (a Pigeonhole entry, maybe outdated), here (points to
// this Pigeonhole) and a short description.
func classify(e map[string]any, t Target) (ours, here bool, desc string) {
	if u := str(e["url"]); u != "" {
		p, err := url.Parse(u)
		if err == nil {
			h := p.Hostname()
			ours = (h == "127.0.0.1" || h == "localhost" || h == "::1") && strings.TrimSuffix(p.Path, "/") == "/mcp"
		}
		return ours, ours && u == t.MCPURL, u
	}
	var cmd string
	var args []string
	switch c := e["command"].(type) {
	case string:
		cmd, args = c, strs(e["args"])
	case []any: // OpenCode: command and arguments in one array
		if s := strs(c); len(s) > 0 {
			cmd, args = s[0], s[1:]
		}
	}
	if cmd == "" {
		b, _ := json.Marshal(e)
		return false, false, string(b)
	}
	base := strings.ToLower(filepath.Base(strings.ReplaceAll(cmd, `\`, "/")))
	ours = base == "pigeonholed" || base == "pigeonholed.exe"
	stdio := false
	for _, a := range args {
		if a == "mcp-stdio" {
			stdio = true
		}
	}
	return ours, ours && stdio && samePath(cmd, t.BridgePath), cmd
}

// subset: every key of want has an equal value in got.
func subset(want, got map[string]any) bool {
	for k, v := range want {
		if !reflect.DeepEqual(normalize(v), normalize(got[k])) {
			return false
		}
	}
	return true
}

func normalize(v any) any {
	switch x := v.(type) {
	case []string:
		out := make([]any, len(x))
		for i, s := range x {
			out[i] = s
		}
		return out
	case []any:
		return x
	}
	return v
}

func (m *Manager) status(c client, t Target) (Status, []byte, fs.FileMode, bool, map[string]any, []string, error) {
	path, f := c.config(m.Env)
	s := Status{ID: c.id, Name: c.name, ConfigPath: path, Transport: c.transport, Installed: c.installed(m.Env)}
	data, mode, ok, err := readConfig(path)
	if err != nil {
		s.State, s.Error = StateError, err.Error()
		if !s.Installed {
			s.State = StateNotInstalled
		}
		return s, nil, 0, false, nil, nil, err
	}
	entry, at, err := readEntry(c, data, f)
	if err != nil {
		s.State, s.Error = StateError, err.Error()
		if !s.Installed {
			s.State = StateNotInstalled
		}
		return s, data, mode, ok, nil, nil, err
	}
	switch {
	case !s.Installed && entry == nil:
		s.State = StateNotInstalled
	case entry == nil:
		s.State = StateReady
	default:
		s.Installed = true // a config that names us counts as installed
		ours, here, desc := classify(entry, t)
		want, _ := c.paths(data, f)
		switch {
		case here && subset(c.desired(t), entry) && reflect.DeepEqual(at, want):
			s.State = StateConnected
		case ours:
			s.State, s.Existing = StateOutdated, desc
		default:
			s.State, s.Existing = StateConflict, desc
		}
	}
	return s, data, mode, ok, entry, at, nil
}

// List reports every supported client.
func (m *Manager) List(t Target) []Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Status, 0, len(registry))
	for _, c := range registry {
		s, _, _, _, _, _, _ := m.status(c, t)
		out = append(out, s)
	}
	return out
}

// Get reports one client.
func (m *Manager) Get(id string, t Target) (Status, error) {
	c, ok := find(id)
	if !ok {
		return Status{}, ErrUnknown
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	s, _, _, _, _, _, _ := m.status(c, t)
	return s, nil
}

func (t Target) valid(c client) error {
	if c.transport == "stdio" {
		if t.BridgePath == "" || !filepath.IsAbs(t.BridgePath) {
			return errors.New("the path of the Pigeonhole bridge is unknown")
		}
		return nil
	}
	if !strings.HasPrefix(t.MCPURL, "http://127.0.0.1:") {
		return errors.New("the MCP address is unknown")
	}
	return nil
}

// Connect adds (or updates) the Pigeonhole entry. A different server already registered
// under EntryName is a *ConflictError unless replace is set.
func (m *Manager) Connect(id string, t Target, replace bool) (Result, error) {
	return m.edit(id, t, func(c client, s Status, data []byte, f format, at []string) ([]byte, error) {
		if s.State == StateConnected {
			return nil, nil
		}
		if s.State == StateConflict && !replace {
			return nil, &ConflictError{Existing: s.Existing}
		}
		want, read := c.paths(data, f)
		out := data
		var err error
		// Drop the entry from the places it should no longer be.
		for _, p := range read {
			if reflect.DeepEqual(p, want) {
				continue
			}
			if out, err = deleteAt(out, f, p); err != nil {
				return nil, err
			}
		}
		return setAt(out, f, want, c.desired(t))
	})
}

// Disconnect removes the Pigeonhole entry. A different server registered under EntryName
// is left alone (*ConflictError).
func (m *Manager) Disconnect(id string, t Target) (Result, error) {
	return m.edit(id, t, func(c client, s Status, data []byte, f format, at []string) ([]byte, error) {
		switch s.State {
		case StateConflict:
			return nil, &ConflictError{Existing: s.Existing}
		case StateReady, StateNotInstalled:
			return nil, nil
		}
		_, read := c.paths(data, f)
		out := data
		var err error
		for _, p := range read {
			if out, err = deleteAt(out, f, p); err != nil {
				return nil, err
			}
		}
		return out, nil
	})
}

func setAt(data []byte, f format, path []string, v map[string]any) ([]byte, error) {
	if f == fmtTOML {
		body, err := tomlBody(v)
		if err != nil {
			return nil, err
		}
		return tomlSetTable(data, path, body)
	}
	return jsonSet(data, f == fmtJSONC, path, ordered(v))
}

func deleteAt(data []byte, f format, path []string) ([]byte, error) {
	if f == fmtTOML {
		return tomlDeleteTable(data, path)
	}
	return jsonDelete(data, f == fmtJSONC, path)
}

// ordered writes "type" first, then "url" / "command", then "args", like the clients' docs.
type orderedEntry map[string]any

func ordered(v map[string]any) orderedEntry { return orderedEntry(v) }

func (o orderedEntry) MarshalJSON() ([]byte, error) {
	order := []string{"type", "url", "command", "args"}
	var b bytes.Buffer
	b.WriteByte('{')
	n := 0
	put := func(k string, v any) error {
		if n > 0 {
			b.WriteByte(',')
		}
		n++
		kb, _ := json.Marshal(k)
		var vb bytes.Buffer
		enc := json.NewEncoder(&vb)
		enc.SetEscapeHTML(false)
		if err := enc.Encode(v); err != nil {
			return err
		}
		b.Write(kb)
		b.WriteByte(':')
		b.Write(bytes.TrimRight(vb.Bytes(), "\n"))
		return nil
	}
	seen := map[string]bool{}
	for _, k := range order {
		if v, ok := o[k]; ok {
			seen[k] = true
			if err := put(k, v); err != nil {
				return nil, err
			}
		}
	}
	for k, v := range o {
		if !seen[k] {
			if err := put(k, v); err != nil {
				return nil, err
			}
		}
	}
	b.WriteByte('}')
	return b.Bytes(), nil
}

type editFn func(c client, s Status, data []byte, f format, at []string) ([]byte, error)

func (m *Manager) edit(id string, t Target, fn editFn) (Result, error) {
	c, ok := find(id)
	if !ok {
		return Result{}, ErrUnknown
	}
	if err := t.valid(c); err != nil {
		return Result{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now
	if m.Env.Now != nil {
		now = m.Env.Now
	}
	for attempt := 0; ; attempt++ {
		s, data, mode, existed, _, at, err := m.status(c, t)
		if err != nil {
			if errors.Is(err, ErrUnsafe) {
				return Result{Status: s}, err
			}
			return Result{Status: s}, fmt.Errorf("%w: %s: %v", ErrConfig, s.ConfigPath, err)
		}
		if !s.Installed {
			return Result{Status: s}, ErrNotInstalled
		}
		_, f := c.config(m.Env)
		out, err := fn(c, s, data, f, at)
		if err != nil {
			var ce *ConflictError
			if errors.As(err, &ce) {
				return Result{Status: s}, err
			}
			return Result{Status: s}, fmt.Errorf("%w: %s: %v", ErrConfig, s.ConfigPath, err)
		}
		if out == nil || bytes.Equal(out, data) {
			return Result{Status: s}, nil
		}
		if err := validate(out, f); err != nil {
			return Result{Status: s}, fmt.Errorf("%w: %s: %v", ErrConfig, s.ConfigPath, err)
		}
		res := Result{Changed: true}
		if existed {
			if res.Backup, err = backup(s.ConfigPath, data, now()); err != nil {
				return Result{Status: s}, fmt.Errorf("backup failed: %w", err)
			}
		} else {
			mode = 0o600
		}
		check := func() error {
			cur, _, ok, err := readConfig(s.ConfigPath)
			if err != nil {
				return err
			}
			if ok != existed || !bytes.Equal(cur, data) {
				return errChanged
			}
			return nil
		}
		err = writeAtomic(s.ConfigPath, out, mode, check)
		if errors.Is(err, errChanged) && attempt == 0 {
			continue // the client rewrote its file meanwhile: start over from the new content
		}
		if err != nil {
			return Result{Status: s}, err
		}
		res.Status, _, _, _, _, _, _ = m.status(c, t)
		return res, nil
	}
}

func validate(out []byte, f format) error {
	switch f {
	case fmtTOML:
		var v map[string]any
		return toml.Unmarshal(out, &v)
	case fmtJSON:
		if !json.Valid(bytes.TrimPrefix(out, []byte("\xef\xbb\xbf"))) {
			return errors.New("the edited file would not be valid JSON")
		}
	}
	_, _, err := parseJSONDoc(out, f == fmtJSONC)
	return err
}
