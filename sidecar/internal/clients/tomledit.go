package clients

// Codex keeps MCP servers in ~/.codex/config.toml as [mcp_servers.<name>] tables. go-toml
// parses the file (to read the entry and to check every edit); the edit itself replaces only
// the lines of that table and its sub-tables, so comments, other tables and their formatting
// stay as they were.

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	toml "github.com/pelletier/go-toml/v2"
)

type tomlBlock struct{ start, end int } // line indexes, end exclusive

// tomlHeader parses a table header line ("[a.b]", "[[a]]", `[a."b c"]  # x`). ok=false for
// anything else.
func tomlHeader(line string) (path []string, ok bool) {
	t := strings.TrimSpace(line)
	if !strings.HasPrefix(t, "[") {
		return nil, false
	}
	t = strings.TrimPrefix(t, "[")
	t = strings.TrimPrefix(t, "[")
	var cur strings.Builder
	for i := 0; i < len(t); i++ {
		c := t[i]
		switch {
		case c == '"' || c == '\'':
			j := i + 1
			for j < len(t) && t[j] != c {
				if c == '"' && t[j] == '\\' {
					j++
				}
				j++
			}
			if j >= len(t) {
				return nil, false
			}
			if c == '"' {
				var s string
				if err := toml.Unmarshal([]byte("k = "+t[i:j+1]), &struct {
					K *string `toml:"k"`
				}{&s}); err != nil {
					return nil, false
				}
				cur.WriteString(s)
			} else {
				cur.WriteString(t[i+1 : j])
			}
			i = j
		case c == '.':
			path = append(path, cur.String())
			cur.Reset()
		case c == ']':
			return append(path, cur.String()), true
		case c == ' ' || c == '\t':
		default:
			cur.WriteByte(c)
		}
	}
	return nil, false
}

// tomlLines splits src into lines (without the line ending) and reports which lines start a
// table, skipping lines inside multi-line strings.
func tomlLines(src string) (lines []string, headers map[int][]string) {
	src = strings.ReplaceAll(src, "\r\n", "\n")
	lines = strings.Split(src, "\n")
	headers = map[int][]string{}
	inML := "" // the delimiter of an open multi-line string
	for i, l := range lines {
		if inML == "" {
			if p, ok := tomlHeader(l); ok {
				headers[i] = p
				continue
			}
		}
		// Track """ and ''' toggles outside comments.
		rest := l
		for {
			if inML == "" {
				h := strings.IndexByte(rest, '#')
				d := strings.Index(rest, `"""`)
				s := strings.Index(rest, `'''`)
				first, delim := -1, ""
				if d >= 0 && (s < 0 || d < s) {
					first, delim = d, `"""`
				} else if s >= 0 {
					first, delim = s, `'''`
				}
				if first < 0 || (h >= 0 && h < first) {
					break
				}
				inML = delim
				rest = rest[first+3:]
			} else {
				e := strings.Index(rest, inML)
				if e < 0 {
					break
				}
				rest = rest[e+3:]
				inML = ""
			}
		}
	}
	return lines, headers
}

func hasPrefix(p, prefix []string) bool {
	if len(p) < len(prefix) {
		return false
	}
	for i := range prefix {
		if p[i] != prefix[i] {
			return false
		}
	}
	return true
}

// tomlBlocks finds the tables at path and below it. Trailing blank and comment lines stay
// with whatever follows.
func tomlBlocks(lines []string, headers map[int][]string, path []string) []tomlBlock {
	var out []tomlBlock
	for i := 0; i < len(lines); i++ {
		p, ok := headers[i]
		if !ok || !hasPrefix(p, path) {
			continue
		}
		j := i + 1
		for j < len(lines) {
			if _, h := headers[j]; h {
				break
			}
			j++
		}
		end := j
		for end > i+1 {
			t := strings.TrimSpace(lines[end-1])
			if t != "" && !strings.HasPrefix(t, "#") {
				break
			}
			end--
		}
		out = append(out, tomlBlock{i, end})
		i = j - 1
	}
	return out
}

// tomlGet decodes src and returns the table at path (nil when absent).
func tomlGet(src []byte, path []string) (map[string]any, error) {
	var m map[string]any
	if err := toml.Unmarshal(src, &m); err != nil {
		return nil, fmt.Errorf("invalid TOML: %w", err)
	}
	var cur any = m
	for i, k := range path {
		t, ok := cur.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("%q is not a table", strings.Join(path[:i], "."))
		}
		if cur, ok = t[k]; !ok {
			return nil, nil
		}
	}
	t, ok := cur.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("%q is not a table", strings.Join(path, "."))
	}
	return t, nil
}

func tomlKey(k string) string {
	for _, c := range k {
		if !(c == '-' || c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')) {
			return fmt.Sprintf("%q", k)
		}
	}
	return k
}

// errInlineTOML: the entry exists, but not as its own [table]; editing it by hand is safer.
var errInlineTOML = errors.New("the entry is not written as its own [table]; edit it by hand")

// tomlSetTable replaces (or appends) the table at path with body (TOML key/value lines).
func tomlSetTable(src []byte, path []string, body string) ([]byte, error) {
	return tomlEdit(src, path, &body)
}

// tomlDeleteTable removes the table at path and its sub-tables.
func tomlDeleteTable(src []byte, path []string) ([]byte, error) {
	return tomlEdit(src, path, nil)
}

func tomlEdit(src []byte, path []string, body *string) ([]byte, error) {
	cur, err := tomlGet(src, path)
	if err != nil {
		return nil, err
	}
	nl := "\n"
	if strings.Contains(string(src), "\r\n") {
		nl = "\r\n"
	}
	lines, headers := tomlLines(string(src))
	blocks := tomlBlocks(lines, headers, path)
	if cur != nil && len(blocks) == 0 {
		return nil, errInlineTOML
	}
	if cur == nil && body == nil {
		return src, nil
	}
	var parts []string
	for _, k := range path {
		parts = append(parts, tomlKey(k))
	}
	var add []string
	if body != nil {
		add = append([]string{"[" + strings.Join(parts, ".") + "]"}, strings.Split(strings.TrimRight(*body, "\n"), "\n")...)
	}
	var out []string
	at := -1
	prev := 0
	for _, b := range blocks {
		out = append(out, lines[prev:b.start]...)
		if at < 0 {
			at = len(out)
		}
		prev = b.end
		// Do not leave two blank lines where a table was.
		if prev < len(lines) && strings.TrimSpace(lines[prev]) == "" && (len(out) == 0 || strings.TrimSpace(out[len(out)-1]) == "") {
			prev++
		}
	}
	out = append(out, lines[prev:]...)
	if add != nil {
		if at < 0 {
			// Append after one blank line.
			for len(out) > 0 && strings.TrimSpace(out[len(out)-1]) == "" {
				out = out[:len(out)-1]
			}
			if len(out) > 0 {
				out = append(out, "")
			}
			out = append(out, add...)
			out = append(out, "")
		} else {
			if at < len(out) && strings.TrimSpace(out[at]) != "" {
				add = append(add, "")
			}
			out = append(out[:at], append(add, out[at:]...)...)
		}
	}
	res := []byte(strings.Join(out, nl))
	// The result must parse and hold exactly what was asked.
	got, err := tomlGet(res, path)
	if err != nil {
		return nil, fmt.Errorf("the edited file would not be valid: %w", err)
	}
	if body == nil && got != nil {
		return nil, errInlineTOML
	}
	if body != nil && got == nil {
		return nil, errInlineTOML
	}
	return res, nil
}

// tomlBody writes v as key = value lines (sorted keys), using basic strings like the
// clients' docs do.
func tomlBody(v map[string]any) (string, error) {
	keys := make([]string, 0, len(v))
	for k := range v {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, k := range keys {
		var val string
		switch x := v[k].(type) {
		case string:
			val = tomlString(x)
		case []any:
			parts := make([]string, len(x))
			for i, e := range x {
				s, ok := e.(string)
				if !ok {
					return "", fmt.Errorf("unsupported value for %s", k)
				}
				parts[i] = tomlString(s)
			}
			val = "[" + strings.Join(parts, ", ") + "]"
		default:
			return "", fmt.Errorf("unsupported value for %s", k)
		}
		b.WriteString(tomlKey(k) + " = " + val + "\n")
	}
	return b.String(), nil
}

// tomlString is a TOML basic string (JSON escapes are valid TOML escapes).
func tomlString(s string) string {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s)
	return strings.TrimRight(b.String(), "\n")
}
