package clients

// A small JSON / JSONC editor that changes one member of a document by splicing text, so
// every other key, the key order, the indentation and (in JSONC) comments stay exactly as
// they were. It only understands what it needs: objects, the spans of values and the
// whitespace and comments between tokens.

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// errCommentsLost is returned when an edit would delete a comment in a JSONC file.
var errCommentsLost = errors.New("the change would delete comments in this file")

type jsonMember struct {
	key              string
	keyStart         int // the opening quote of the key
	valStart, valEnd int // the value, end exclusive
	comma            int // the comma after the value, -1 when there is none
}

type jsonObject struct {
	open, close int // positions of '{' and '}'
	members     []jsonMember
}

type jsonDoc struct {
	src      []byte
	comments bool     // JSONC: // and /* */ comments and trailing commas allowed
	spans    [][2]int // comment spans, filled while scanning
}

type jsonSyntaxError struct {
	off int
	msg string
}

func (e *jsonSyntaxError) Error() string {
	return fmt.Sprintf("invalid JSON at byte %d: %s", e.off, e.msg)
}

func (d *jsonDoc) fail(off int, format string, a ...any) error {
	return &jsonSyntaxError{off: off, msg: fmt.Sprintf(format, a...)}
}

// ws skips whitespace and, in JSONC, comments.
func (d *jsonDoc) ws(i int) (int, error) {
	s := d.src
	for i < len(s) {
		switch c := s[i]; {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			i++
		case c == '/' && d.comments && i+1 < len(s) && s[i+1] == '/':
			j := bytes.IndexByte(s[i:], '\n')
			end := len(s)
			if j >= 0 {
				end = i + j
			}
			d.spans = append(d.spans, [2]int{i, end})
			i = end
		case c == '/' && d.comments && i+1 < len(s) && s[i+1] == '*':
			j := bytes.Index(s[i+2:], []byte("*/"))
			if j < 0 {
				return 0, d.fail(i, "unterminated comment")
			}
			end := i + 2 + j + 2
			d.spans = append(d.spans, [2]int{i, end})
			i = end
		case c == 0xEF && i == 0 && len(s) >= 3 && s[1] == 0xBB && s[2] == 0xBF: // BOM
			i += 3
		default:
			return i, nil
		}
	}
	return i, nil
}

func (d *jsonDoc) str(i int) (int, error) {
	s := d.src
	if i >= len(s) || s[i] != '"' {
		return 0, d.fail(i, "expected a string")
	}
	for j := i + 1; j < len(s); j++ {
		switch s[j] {
		case '\\':
			j++
		case '"':
			return j + 1, nil
		case '\n':
			return 0, d.fail(j, "newline in string")
		}
	}
	return 0, d.fail(i, "unterminated string")
}

// value scans one value starting at i (no leading whitespace) and returns its end.
func (d *jsonDoc) value(i int) (int, error) {
	s := d.src
	if i >= len(s) {
		return 0, d.fail(i, "unexpected end of file")
	}
	switch c := s[i]; {
	case c == '{':
		o, err := d.object(i)
		if err != nil {
			return 0, err
		}
		return o.close + 1, nil
	case c == '[':
		j, err := d.ws(i + 1)
		if err != nil {
			return 0, err
		}
		if j < len(s) && s[j] == ']' {
			return j + 1, nil
		}
		for {
			if j, err = d.value(j); err != nil {
				return 0, err
			}
			if j, err = d.ws(j); err != nil {
				return 0, err
			}
			if j >= len(s) {
				return 0, d.fail(j, "unterminated array")
			}
			if s[j] == ']' {
				return j + 1, nil
			}
			if s[j] != ',' {
				return 0, d.fail(j, "expected ',' or ']'")
			}
			if j, err = d.ws(j + 1); err != nil {
				return 0, err
			}
			if d.comments && j < len(s) && s[j] == ']' {
				return j + 1, nil
			}
		}
	case c == '"':
		return d.str(i)
	default:
		j := i
		for j < len(s) && (s[j] == '-' || s[j] == '+' || s[j] == '.' || (s[j] >= '0' && s[j] <= '9') || (s[j] >= 'a' && s[j] <= 'z') || (s[j] >= 'A' && s[j] <= 'Z')) {
			j++
		}
		lit := string(s[i:j])
		if j == i {
			return 0, d.fail(i, "unexpected character %q", c)
		}
		var v any
		if lit != "true" && lit != "false" && lit != "null" && json.Unmarshal([]byte(lit), &v) != nil {
			return 0, d.fail(i, "invalid literal %q", lit)
		}
		return j, nil
	}
}

func (d *jsonDoc) object(i int) (jsonObject, error) {
	s := d.src
	o := jsonObject{open: i}
	j, err := d.ws(i + 1)
	if err != nil {
		return o, err
	}
	if j < len(s) && s[j] == '}' {
		o.close = j
		return o, nil
	}
	for {
		if j >= len(s) {
			return o, d.fail(j, "unterminated object")
		}
		m := jsonMember{keyStart: j, comma: -1}
		ke, err := d.str(j)
		if err != nil {
			return o, err
		}
		if err := json.Unmarshal(s[j:ke], &m.key); err != nil {
			return o, d.fail(j, "invalid key")
		}
		if j, err = d.ws(ke); err != nil {
			return o, err
		}
		if j >= len(s) || s[j] != ':' {
			return o, d.fail(j, "expected ':'")
		}
		if j, err = d.ws(j + 1); err != nil {
			return o, err
		}
		m.valStart = j
		if m.valEnd, err = d.value(j); err != nil {
			return o, err
		}
		if j, err = d.ws(m.valEnd); err != nil {
			return o, err
		}
		if j >= len(s) {
			return o, d.fail(j, "unterminated object")
		}
		if s[j] == '}' {
			o.members = append(o.members, m)
			o.close = j
			return o, nil
		}
		if s[j] != ',' {
			return o, d.fail(j, "expected ',' or '}'")
		}
		m.comma = j
		o.members = append(o.members, m)
		if j, err = d.ws(j + 1); err != nil {
			return o, err
		}
		if j < len(s) && s[j] == '}' {
			if !d.comments {
				return o, d.fail(j, "trailing comma")
			}
			o.close = j
			return o, nil
		}
	}
}

// root parses the whole document; it must be one object. An empty file is an empty object.
func parseJSONDoc(src []byte, comments bool) (*jsonDoc, jsonObject, error) {
	if len(bytes.TrimSpace(src)) == 0 {
		src = []byte("{}\n")
	}
	d := &jsonDoc{src: src, comments: comments}
	i, err := d.ws(0)
	if err != nil {
		return nil, jsonObject{}, err
	}
	if i >= len(src) || src[i] != '{' {
		return nil, jsonObject{}, d.fail(i, "the file is not a JSON object")
	}
	o, err := d.object(i)
	if err != nil {
		return nil, jsonObject{}, err
	}
	end, err := d.ws(o.close + 1)
	if err != nil {
		return nil, jsonObject{}, err
	}
	if end != len(src) {
		return nil, jsonObject{}, d.fail(end, "unexpected content after the object")
	}
	return d, o, nil
}

func (o jsonObject) find(key string) (jsonMember, int, bool) {
	// The last duplicate wins, as in every JSON parser these clients use.
	for i := len(o.members) - 1; i >= 0; i-- {
		if o.members[i].key == key {
			return o.members[i], i, true
		}
	}
	return jsonMember{}, -1, false
}

// lookup returns the raw value at path, or found=false. A non-object on the way is an error.
func (d *jsonDoc) lookup(root jsonObject, path []string) (raw []byte, found bool, err error) {
	o := root
	for i, k := range path {
		m, _, ok := o.find(k)
		if !ok {
			return nil, false, nil
		}
		if i == len(path)-1 {
			return d.src[m.valStart:m.valEnd], true, nil
		}
		if d.src[m.valStart] != '{' {
			return nil, false, fmt.Errorf("%q is not an object", strings.Join(path[:i+1], "."))
		}
		if o, err = d.object(m.valStart); err != nil {
			return nil, false, err
		}
	}
	return nil, false, nil
}

// lineIndent is the leading whitespace of the line holding position i.
func (d *jsonDoc) lineIndent(i int) string {
	start := bytes.LastIndexByte(d.src[:i], '\n') + 1
	j := start
	for j < len(d.src) && (d.src[j] == ' ' || d.src[j] == '\t') {
		j++
	}
	return string(d.src[start:j])
}

// unit guesses the indentation step of the document (two spaces by default).
func (d *jsonDoc) unit() string {
	for _, line := range strings.Split(string(d.src), "\n") {
		t := strings.TrimLeft(line, " \t")
		if t != "" && len(t) < len(line) {
			return line[:len(line)-len(t)]
		}
	}
	return "  "
}

func (d *jsonDoc) newline() string {
	if bytes.Contains(d.src, []byte("\r\n")) {
		return "\r\n"
	}
	return "\n"
}

// lineSpan widens [a, b) to whole lines when only blanks surround it on its lines.
func (d *jsonDoc) lineSpan(a, b int) (int, int) {
	s := d.src
	i := a
	for i > 0 && (s[i-1] == ' ' || s[i-1] == '\t') {
		i--
	}
	if i > 0 && s[i-1] != '\n' {
		return a, b
	}
	j := b
	for j < len(s) && (s[j] == ' ' || s[j] == '\t' || s[j] == '\r') {
		j++
	}
	if j >= len(s) || s[j] != '\n' {
		return a, b
	}
	return i, j + 1
}

// eol returns the end of the line at i when only blanks and a // comment follow i, else i.
func (d *jsonDoc) eol(i int) int {
	j := i
	for j < len(d.src) && (d.src[j] == ' ' || d.src[j] == '\t') {
		j++
	}
	if d.comments && j+1 < len(d.src) && d.src[j] == '/' && d.src[j+1] == '/' {
		for j < len(d.src) && d.src[j] != '\n' {
			j++
		}
	}
	if j < len(d.src) && d.src[j] == '\r' {
		return j
	}
	if j >= len(d.src) || d.src[j] == '\n' {
		return j
	}
	return i
}

func (d *jsonDoc) commentIn(a, b int) bool {
	for _, sp := range d.spans {
		if sp[0] < b && sp[1] > a {
			return true
		}
	}
	return false
}

func encodeJSON(v any, prefix, unit string, compact bool) (string, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if !compact {
		enc.SetIndent(prefix, unit)
	}
	if err := enc.Encode(v); err != nil {
		return "", err
	}
	return strings.TrimRight(b.String(), "\n"), nil
}

func splice(src []byte, a, b int, with string) []byte {
	out := make([]byte, 0, len(src)-(b-a)+len(with))
	out = append(out, src[:a]...)
	out = append(out, with...)
	return append(out, src[b:]...)
}

// jsonSet returns src with path set to v (objects on the way are created).
func jsonSet(src []byte, comments bool, path []string, v any) ([]byte, error) {
	d, o, err := parseJSONDoc(src, comments)
	if err != nil {
		return nil, err
	}
	src = d.src
	unit := d.unit()
	nl := d.newline()
	for i, k := range path {
		m, _, ok := o.find(k)
		last := i == len(path)-1
		if ok && last {
			if comments && d.commentIn(m.valStart, m.valEnd) {
				return nil, errCommentsLost
			}
			ind := d.lineIndent(m.keyStart)
			compact := !bytes.ContainsAny(src[o.open:o.close], "\n")
			val, err := encodeJSON(v, ind, unit, compact)
			if err != nil {
				return nil, err
			}
			return fixNL(splice(src, m.valStart, m.valEnd, val), nl), nil
		}
		if ok {
			if src[m.valStart] != '{' {
				return nil, fmt.Errorf("%q is not an object", strings.Join(path[:i+1], "."))
			}
			if o, err = d.object(m.valStart); err != nil {
				return nil, err
			}
			continue
		}
		// Insert path[i:] into o.
		var val any = v
		for j := len(path) - 1; j > i; j-- {
			val = map[string]any{path[j]: val}
		}
		key, _ := json.Marshal(k)
		compact := len(o.members) > 0 && !bytes.ContainsAny(src[o.open:o.close], "\n")
		if compact {
			s, err := encodeJSON(val, "", "", true)
			if err != nil {
				return nil, err
			}
			lm := o.members[len(o.members)-1]
			if lm.comma >= 0 {
				return splice(src, lm.comma+1, lm.comma+1, string(key)+":"+s+","), nil
			}
			return splice(src, lm.valEnd, lm.valEnd, ","+string(key)+":"+s), nil
		}
		var ind string
		if len(o.members) > 0 {
			ind = d.lineIndent(o.members[0].keyStart)
		} else {
			ind = d.lineIndent(o.open) + unit
		}
		s, err := encodeJSON(val, ind, unit, false)
		if err != nil {
			return nil, err
		}
		member := string(key) + ": " + s
		if len(o.members) == 0 {
			// Replace the inside of "{}" (keeping a comment there would need a guess at where
			// it belongs, so refuse in that rare case).
			if comments && d.commentIn(o.open, o.close) {
				return nil, errCommentsLost
			}
			return fixNL(splice(src, o.open+1, o.close, nl+ind+member+nl+d.lineIndent(o.open)), nl), nil
		}
		// Insert at the end of the last member's line, after any comment on it.
		lm := o.members[len(o.members)-1]
		if lm.comma >= 0 {
			at := d.eol(lm.comma + 1)
			return fixNL(splice(src, at, at, nl+ind+member+","), nl), nil
		}
		at := d.eol(lm.valEnd)
		out := splice(src, at, at, nl+ind+member)
		return fixNL(splice(out, lm.valEnd, lm.valEnd, ","), nl), nil
	}
	return nil, errors.New("empty path")
}

// fixNL turns the encoder's "\n" into the file's line ending.
func fixNL(b []byte, nl string) []byte {
	if nl == "\n" {
		return b
	}
	s := strings.ReplaceAll(string(b), "\r\n", "\n")
	return []byte(strings.ReplaceAll(s, "\n", nl))
}

// jsonDelete removes the member at path. Missing: src unchanged.
func jsonDelete(src []byte, comments bool, path []string) ([]byte, error) {
	d, o, err := parseJSONDoc(src, comments)
	if err != nil {
		return nil, err
	}
	src = d.src
	for i, k := range path {
		m, idx, ok := o.find(k)
		if !ok {
			return src, nil
		}
		if i < len(path)-1 {
			if src[m.valStart] != '{' {
				return nil, fmt.Errorf("%q is not an object", strings.Join(path[:i+1], "."))
			}
			if o, err = d.object(m.valStart); err != nil {
				return nil, err
			}
			continue
		}
		var a, b int
		switch {
		case len(o.members) == 1:
			a, b = o.open+1, o.close
		case idx < len(o.members)-1 || m.comma >= 0:
			a, b = d.lineSpan(m.keyStart, m.comma+1)
		default:
			// The last member: drop the previous member's comma too.
			prev := o.members[idx-1]
			a, b = d.lineSpan(m.keyStart, m.valEnd)
			if comments && d.commentIn(a, b) {
				return nil, errCommentsLost
			}
			out := splice(src, a, b, "")
			return splice(out, prev.comma, prev.comma+1, ""), nil
		}
		if comments && d.commentIn(a, b) {
			return nil, errCommentsLost
		}
		return splice(src, a, b, ""), nil
	}
	return src, nil
}
