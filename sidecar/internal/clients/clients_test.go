package clients

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

const testURL = "http://127.0.0.1:47821/mcp"

var (
	testBridge = func() string {
		if runtime.GOOS == "windows" {
			return `C:\Program Files\Pigeonhole\pigeonholed.exe`
		}
		return "/Applications/Pigeonhole.app/Contents/MacOS/pigeonholed"
	}()
	testTarget = Target{MCPURL: testURL, BridgePath: testBridge}
)

// jsonText is s as it appears inside a JSON string.
func jsonText(s string) string {
	b, _ := json.Marshal(s)
	return string(b[1 : len(b)-1])
}

type fixture struct {
	id       string
	rel      string // config path relative to HOME
	marker   string // a directory that makes the client "installed"
	existing string // a config with other servers and settings, no Pigeonhole entry
	keep     []string
	// with returns a config holding the given entry (JSON object text, or TOML body).
	with     func(entry string) string
	foreign  string
	outdated string
}

func jsonWith(prefix string) func(string) string {
	return func(e string) string {
		return "{\n  \"keep\": true,\n  " + prefix + "{\n    \"pigeonhole\": " + e + "\n  }" + strings.Repeat("}", strings.Count(prefix, "{")) + "\n}\n"
	}
}

var fixtures = []fixture{
	{
		id: "claude-code", rel: ".claude.json", marker: ".claude",
		existing: "{\n  \"numStartups\": 5,\n  \"mcpServers\": {\n    \"other\": {\n      \"type\": \"stdio\",\n      \"command\": \"npx\",\n      \"args\": [\"x\"]\n    }\n  },\n  \"projects\": {\"/a\": {\"mcpServers\": {}}}\n}\n",
		keep:     []string{`"numStartups": 5`, `"args": ["x"]`, `"projects": {"/a": {"mcpServers": {}}}`},
		with:     jsonWith(`"mcpServers": `),
		foreign:  `{"type": "http", "url": "https://example.com/mcp"}`,
		outdated: `{"type": "http", "url": "http://127.0.0.1:1111/mcp", "headers": {"Authorization": "Bearer wag_old"}}`,
	},
	{
		id: "claude-desktop", rel: "Library/Application Support/Claude/claude_desktop_config.json", marker: "Library/Application Support/Claude",
		existing: "{\n  \"globalShortcut\": \"\",\n  \"mcpServers\": {\n    \"other\": {\"command\": \"npx\", \"args\": [\"x\"]}\n  }\n}\n",
		keep:     []string{`"globalShortcut": ""`, `"other": {"command": "npx", "args": ["x"]}`},
		with:     jsonWith(`"mcpServers": `),
		foreign:  `{"command": "npx", "args": ["some-pigeonhole-clone"]}`,
		outdated: `{"command": "/old/Pigeonhole.app/Contents/MacOS/pigeonholed", "args": ["mcp-stdio"], "env": {"PIGEONHOLE_AGENT_TOKEN": "wag_old"}}`,
	},
	{
		id: "codex", rel: ".codex/config.toml", marker: ".codex",
		existing: "model = \"gpt-5\" # default\n\n# my servers\n[mcp_servers.other]\ncommand = \"npx\"\nargs = [\"x\"]\n\n[profiles.fast]\nmodel = \"o4\"\n",
		keep:     []string{`model = "gpt-5" # default`, "# my servers\n[mcp_servers.other]\ncommand = \"npx\"\nargs = [\"x\"]", "[profiles.fast]\nmodel = \"o4\""},
		with: func(e string) string {
			return "model = \"gpt-5\"\n\n[mcp_servers.pigeonhole]\n" + e + "\n\n[mcp_servers.pigeonhole.env]\nX = \"1\"\n\n[profiles.fast]\nmodel = \"o4\"\n"
		},
		foreign:  `command = "npx"` + "\n" + `args = ["other"]`,
		outdated: `url = "http://127.0.0.1:1111/mcp"`,
	},
	{
		id: "cursor", rel: ".cursor/mcp.json", marker: ".cursor",
		existing: "{\n\t\"mcpServers\": {\n\t\t\"other\": {\n\t\t\t\"url\": \"https://example.org/mcp\"\n\t\t}\n\t}\n}\n",
		keep:     []string{"\t\t\"other\": {\n\t\t\t\"url\": \"https://example.org/mcp\"\n\t\t}"},
		with:     jsonWith(`"mcpServers": `),
		foreign:  `{"url": "https://example.com/mcp"}`,
		outdated: `{"url": "http://localhost:1111/mcp"}`,
	},
	{
		id: "opencode", rel: ".config/opencode/opencode.json", marker: ".config/opencode",
		existing: "{\n  // my config\n  \"$schema\": \"https://opencode.ai/config.json\",\n  \"mcp\": {\n    \"other\": {\"type\": \"local\", \"command\": [\"x\"]}, // keep me\n  },\n}\n",
		keep:     []string{"// my config", `"other": {"type": "local", "command": ["x"]}, // keep me`},
		with:     jsonWith(`"mcp": `),
		foreign:  `{"type": "remote", "url": "https://example.com/mcp"}`,
		outdated: `{"type": "local", "command": ["/old/pigeonholed", "mcp-stdio"]}`,
	},
}

func newManager(t *testing.T) (*Manager, string, *time.Time) {
	t.Helper()
	home := t.TempDir()
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	env := Env{
		Home: home, GOOS: "darwin",
		Getenv:   func(string) string { return "" },
		LookPath: func(string) (string, error) { return "", errors.New("not found") },
		Now: func() time.Time {
			now = now.Add(time.Second)
			return now
		},
	}
	return &Manager{Env: env}, home, &now
}

func write(t *testing.T, p, s string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(s), 0o640); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func backups(t *testing.T, p string) []string {
	t.Helper()
	m, err := filepath.Glob(p + BackupInfix + "*")
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func state(t *testing.T, m *Manager, id string) Status {
	t.Helper()
	s, err := m.Get(id, testTarget)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestClients(t *testing.T) {
	for _, fx := range fixtures {
		t.Run(fx.id, func(t *testing.T) {
			t.Run("not installed", func(t *testing.T) {
				m, home, _ := newManager(t)
				if s := state(t, m, fx.id); s.State != StateNotInstalled || s.Installed {
					t.Fatalf("state = %+v", s)
				}
				if _, err := m.Connect(fx.id, testTarget, false); !errors.Is(err, ErrNotInstalled) {
					t.Fatalf("connect: %v", err)
				}
				if _, err := os.Stat(filepath.Join(home, fx.rel)); !errors.Is(err, os.ErrNotExist) {
					t.Fatal("config written for a client that is not installed")
				}
			})

			t.Run("fresh config", func(t *testing.T) {
				m, home, _ := newManager(t)
				if err := os.MkdirAll(filepath.Join(home, fx.marker), 0o700); err != nil {
					t.Fatal(err)
				}
				if s := state(t, m, fx.id); s.State != StateReady {
					t.Fatalf("state = %+v", s)
				}
				res, err := m.Connect(fx.id, testTarget, false)
				if err != nil {
					t.Fatal(err)
				}
				p := filepath.Join(home, fx.rel)
				if !res.Changed || res.Backup != "" || res.Status.State != StateConnected || res.Status.ConfigPath != p {
					t.Fatalf("result = %+v", res)
				}
				if runtime.GOOS != "windows" {
					if fi, _ := os.Stat(p); fi.Mode().Perm() != 0o600 {
						t.Fatalf("mode = %v", fi.Mode())
					}
				}
				if s := read(t, p); strings.Contains(s, "wag_") || strings.Contains(s, "Bearer") {
					t.Fatalf("a secret in the config:\n%s", s)
				}
			})

			t.Run("merge, idempotent, disconnect", func(t *testing.T) {
				m, home, _ := newManager(t)
				p := filepath.Join(home, fx.rel)
				write(t, p, fx.existing)
				res, err := m.Connect(fx.id, testTarget, false)
				if err != nil {
					t.Fatal(err)
				}
				out := read(t, p)
				if res.Status.State != StateConnected || res.Backup == "" || read(t, res.Backup) != fx.existing {
					t.Fatalf("result = %+v\n%s", res, out)
				}
				for _, k := range fx.keep {
					if !strings.Contains(out, k) {
						t.Errorf("lost %q:\n%s", k, out)
					}
				}
				want := testURL
				if fx.id == "claude-desktop" {
					want = jsonText(testBridge)
				}
				if !strings.Contains(out, want) {
					t.Fatalf("entry missing:\n%s", out)
				}
				if runtime.GOOS != "windows" {
					if fi, _ := os.Stat(p); fi.Mode().Perm() != 0o640 {
						t.Fatalf("mode not kept: %v", fi.Mode())
					}
				}

				again, err := m.Connect(fx.id, testTarget, false)
				if err != nil || again.Changed || len(backups(t, p)) != 1 || read(t, p) != out {
					t.Fatalf("re-connect changed something: %+v %v", again, err)
				}

				res, err = m.Disconnect(fx.id, testTarget)
				if err != nil || !res.Changed || res.Status.State != StateReady {
					t.Fatalf("disconnect: %+v %v", res, err)
				}
				gone := read(t, p)
				if strings.Contains(gone, "pigeonhole") {
					t.Fatalf("entry left:\n%s", gone)
				}
				for _, k := range fx.keep {
					if !strings.Contains(gone, k) {
						t.Errorf("disconnect lost %q:\n%s", k, gone)
					}
				}
				if len(backups(t, p)) != 2 {
					t.Fatalf("backups = %v", backups(t, p))
				}
				if res, err := m.Disconnect(fx.id, testTarget); err != nil || res.Changed {
					t.Fatalf("second disconnect: %+v %v", res, err)
				}
			})

			t.Run("outdated entry is updated", func(t *testing.T) {
				m, home, _ := newManager(t)
				p := filepath.Join(home, fx.rel)
				write(t, p, fx.with(fx.outdated))
				if s := state(t, m, fx.id); s.State != StateOutdated || s.Existing == "" {
					t.Fatalf("state = %+v", s)
				}
				res, err := m.Connect(fx.id, testTarget, false)
				if err != nil || res.Status.State != StateConnected {
					t.Fatalf("update: %+v %v\n%s", res, err, read(t, p))
				}
				out := read(t, p)
				if strings.Contains(out, "1111") || strings.Contains(out, "wag_old") || !strings.Contains(out, "keep") && fx.id != "codex" {
					t.Fatalf("update result:\n%s", out)
				}
			})

			t.Run("conflict", func(t *testing.T) {
				m, home, _ := newManager(t)
				p := filepath.Join(home, fx.rel)
				orig := fx.with(fx.foreign)
				write(t, p, orig)
				if s := state(t, m, fx.id); s.State != StateConflict || s.Existing == "" {
					t.Fatalf("state = %+v", s)
				}
				var ce *ConflictError
				if _, err := m.Connect(fx.id, testTarget, false); !errors.As(err, &ce) {
					t.Fatalf("connect: %v", err)
				}
				if _, err := m.Disconnect(fx.id, testTarget); !errors.As(err, &ce) {
					t.Fatalf("disconnect: %v", err)
				}
				if read(t, p) != orig || len(backups(t, p)) != 0 {
					t.Fatal("conflict wrote the file")
				}
				res, err := m.Connect(fx.id, testTarget, true)
				if err != nil || res.Status.State != StateConnected {
					t.Fatalf("replace: %+v %v\n%s", res, err, read(t, p))
				}
				if strings.Contains(read(t, p), "example.com") && fx.id != "codex" {
					t.Fatalf("not replaced:\n%s", read(t, p))
				}
			})

			t.Run("backups rotate", func(t *testing.T) {
				m, home, _ := newManager(t)
				p := filepath.Join(home, fx.rel)
				write(t, p, fx.existing)
				for i := 0; i < 4; i++ {
					if _, err := m.Connect(fx.id, testTarget, false); err != nil {
						t.Fatal(err)
					}
					if _, err := m.Disconnect(fx.id, testTarget); err != nil {
						t.Fatal(err)
					}
				}
				b := backups(t, p)
				if len(b) != KeepBackups {
					t.Fatalf("backups = %v", b)
				}
				if runtime.GOOS != "windows" {
					if fi, _ := os.Stat(b[0]); fi.Mode().Perm() != 0o600 {
						t.Fatalf("backup mode = %v", fi.Mode())
					}
				}
			})

			t.Run("symlink refused", func(t *testing.T) {
				m, home, _ := newManager(t)
				p := filepath.Join(home, fx.rel)
				real := filepath.Join(home, "dotfiles", "config")
				write(t, real, fx.existing)
				if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(real, p); err != nil {
					t.Skip("symlinks unavailable:", err)
				}
				if _, err := m.Connect(fx.id, testTarget, false); !errors.Is(err, ErrUnsafe) {
					t.Fatalf("connect: %v", err)
				}
				if read(t, real) != fx.existing {
					t.Fatal("wrote through the link")
				}
			})

			t.Run("malformed", func(t *testing.T) {
				m, home, _ := newManager(t)
				p := filepath.Join(home, fx.rel)
				bad := fx.existing + "\n[[[ not valid"
				write(t, p, bad)
				if s := state(t, m, fx.id); s.State != StateError || s.Error == "" {
					t.Fatalf("state = %+v", s)
				}
				if _, err := m.Connect(fx.id, testTarget, false); !errors.Is(err, ErrConfig) {
					t.Fatalf("connect: %v", err)
				}
				if read(t, p) != bad || len(backups(t, p)) != 0 {
					t.Fatal("malformed file was touched")
				}
			})
		})
	}
}

func TestUnknownClient(t *testing.T) {
	m, _, _ := newManager(t)
	if _, err := m.Connect("nope", testTarget, false); !errors.Is(err, ErrUnknown) {
		t.Fatal(err)
	}
	if len(m.List(testTarget)) != len(IDs()) {
		t.Fatal("List")
	}
}

func TestEntries(t *testing.T) {
	m, home, _ := newManager(t)
	for _, fx := range fixtures {
		if err := os.MkdirAll(filepath.Join(home, fx.marker), 0o700); err != nil {
			t.Fatal(err)
		}
		if _, err := m.Connect(fx.id, testTarget, false); err != nil {
			t.Fatal(fx.id, err)
		}
	}
	want := map[string]string{
		".claude.json": "{\n  \"mcpServers\": {\n    \"pigeonhole\": {\n      \"type\": \"http\",\n      \"url\": \"http://127.0.0.1:47821/mcp\"\n    }\n  }\n}\n",
		"Library/Application Support/Claude/claude_desktop_config.json": "{\n  \"mcpServers\": {\n    \"pigeonhole\": {\n      \"command\": \"" + jsonText(testBridge) + "\",\n      \"args\": [\n        \"mcp-stdio\",\n        \"--client-name\",\n        \"Claude Desktop\"\n      ]\n    }\n  }\n}\n",
		".cursor/mcp.json":               "{\n  \"mcpServers\": {\n    \"pigeonhole\": {\n      \"url\": \"http://127.0.0.1:47821/mcp\"\n    }\n  }\n}\n",
		".config/opencode/opencode.json": "{\n  \"mcp\": {\n    \"pigeonhole\": {\n      \"type\": \"remote\",\n      \"url\": \"http://127.0.0.1:47821/mcp\"\n    }\n  }\n}\n",
	}
	for rel, w := range want {
		if got := read(t, filepath.Join(home, rel)); got != w {
			t.Errorf("%s:\n%s\nwant:\n%s", rel, got, w)
		}
	}
	codex := read(t, filepath.Join(home, ".codex", "config.toml"))
	if !strings.HasPrefix(codex, "[mcp_servers.pigeonhole]\nurl = ") || !strings.Contains(codex, "http://127.0.0.1:47821/mcp") {
		t.Errorf("codex:\n%s", codex)
	}
}

func TestOpenCodeModernForm(t *testing.T) {
	m, home, _ := newManager(t)
	p := filepath.Join(home, ".config", "opencode", "opencode.jsonc")
	write(t, p, "{\n  \"mcp\": {\n    \"servers\": {},\n    \"pigeonhole\": {\"type\": \"remote\", \"url\": \"http://127.0.0.1:1/mcp\"}\n  }\n}\n")
	if s := state(t, m, "opencode"); s.State != StateOutdated || s.ConfigPath != p {
		t.Fatalf("state = %+v", s)
	}
	if _, err := m.Connect("opencode", testTarget, false); err != nil {
		t.Fatal(err)
	}
	want := "{\n  \"mcp\": {\n    \"servers\": {\n      \"pigeonhole\": {\n        \"type\": \"remote\",\n        \"url\": \"http://127.0.0.1:47821/mcp\"\n      }\n    }\n  }\n}\n"
	if got := read(t, p); got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestJSONCCommentsKept(t *testing.T) {
	// A comment inside our own entry would be lost: refuse rather than drop it.
	m, home, _ := newManager(t)
	p := filepath.Join(home, ".config", "opencode", "opencode.json")
	src := "{\n  \"mcp\": {\n    \"pigeonhole\": {\n      // note\n      \"type\": \"remote\", \"url\": \"http://127.0.0.1:1/mcp\"\n    }\n  }\n}\n"
	write(t, p, src)
	if _, err := m.Connect("opencode", testTarget, false); !errors.Is(err, ErrConfig) {
		t.Fatalf("connect: %v", err)
	}
	if read(t, p) != src {
		t.Fatal("file changed")
	}
}

func TestCodexInlineRefused(t *testing.T) {
	m, home, _ := newManager(t)
	p := filepath.Join(home, ".codex", "config.toml")
	src := "mcp_servers = { pigeonhole = { url = \"https://example.com/mcp\" } }\n"
	write(t, p, src)
	if _, err := m.Connect("codex", testTarget, true); !errors.Is(err, ErrConfig) {
		t.Fatalf("connect: %v", err)
	}
	if read(t, p) != src {
		t.Fatal("file changed")
	}
}

func TestCRLFAndCompact(t *testing.T) {
	m, home, _ := newManager(t)
	p := filepath.Join(home, ".cursor", "mcp.json")
	write(t, p, "{\r\n  \"mcpServers\": {\r\n    \"a\": {\"url\": \"x\"}\r\n  }\r\n}\r\n")
	if _, err := m.Connect("cursor", testTarget, false); err != nil {
		t.Fatal(err)
	}
	if got := read(t, p); strings.Count(got, "\n") != strings.Count(got, "\r\n") {
		t.Fatalf("mixed line endings: %q", got)
	}
	write(t, p, `{"mcpServers":{"a":{"url":"x"}}}`)
	if _, err := m.Connect("cursor", testTarget, false); err != nil {
		t.Fatal(err)
	}
	if got := read(t, p); got != `{"mcpServers":{"a":{"url":"x"},"pigeonhole":{"url":"http://127.0.0.1:47821/mcp"}}}` {
		t.Fatalf("compact: %s", got)
	}
}

func TestStdioNeedsBridge(t *testing.T) {
	m, home, _ := newManager(t)
	if err := os.MkdirAll(filepath.Join(home, "Library", "Application Support", "Claude"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Connect("claude-desktop", Target{MCPURL: testURL}, false); err == nil {
		t.Fatal("connected without a bridge path")
	}
}
