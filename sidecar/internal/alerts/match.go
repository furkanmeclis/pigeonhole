package alerts

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// fold maps letters with diacritics (Turkish and other Latin letters) to their base letter.
var fold = map[rune]rune{
	'ı': 'i', 'İ': 'i', 'I': 'i',
	'ş': 's', 'Ş': 's', 'ș': 's', 'Ș': 's', 'ś': 's', 'š': 's',
	'ğ': 'g', 'Ğ': 'g',
	'ç': 'c', 'Ç': 'c', 'ć': 'c', 'č': 'c',
	'ö': 'o', 'Ö': 'o', 'ò': 'o', 'ó': 'o', 'ô': 'o', 'õ': 'o', 'ø': 'o',
	'ü': 'u', 'Ü': 'u', 'ù': 'u', 'ú': 'u', 'û': 'u',
	'à': 'a', 'á': 'a', 'â': 'a', 'ã': 'a', 'ä': 'a', 'å': 'a', 'Â': 'a',
	'è': 'e', 'é': 'e', 'ê': 'e', 'ë': 'e',
	'ì': 'i', 'í': 'i', 'î': 'i', 'ï': 'i', 'Î': 'i',
	'ñ': 'n', 'ý': 'y', 'ÿ': 'y', 'ž': 'z', 'ź': 'z', 'ż': 'z', 'ł': 'l', 'đ': 'd',
}

// Fold lower-cases s, removes diacritics (Turkish-aware: İ, I and ı all become i) and
// collapses whitespace runs into one space.
func Fold(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	space := true // drop leading space
	for _, r := range s {
		if unicode.Is(unicode.Mn, r) {
			continue // combining mark (decomposed diacritic)
		}
		if f, ok := fold[r]; ok {
			r = f
		} else {
			r = unicode.ToLower(r)
			if f, ok := fold[r]; ok {
				r = f
			}
		}
		if unicode.IsSpace(r) {
			if !space {
				b.WriteByte(' ')
			}
			space = true
			continue
		}
		space = false
		b.WriteRune(r)
	}
	return strings.TrimSuffix(b.String(), " ")
}

type compiled struct {
	w      Word
	folded string
}

// Matcher matches folded text against the configured words. The zero value matches nothing.
type Matcher struct {
	words []compiled
}

// Matcher compiles the configuration; a disabled configuration matches nothing.
func (c Config) Matcher() *Matcher {
	m := &Matcher{}
	if !c.Enabled {
		return m
	}
	for _, w := range c.Words {
		if f := Fold(w.Text); f != "" {
			m.words = append(m.words, compiled{w: w, folded: f})
		}
	}
	return m
}

// Empty reports whether the matcher can never match.
func (m *Matcher) Empty() bool { return m == nil || len(m.words) == 0 }

func wordRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.Is(unicode.Mn, r)
}

// wholeWord reports whether w occurs in t with no letter or digit right before or after it.
func wholeWord(t, w string) bool {
	for i := 0; i <= len(t)-len(w); {
		j := strings.Index(t[i:], w)
		if j < 0 {
			return false
		}
		j += i
		before, after := true, true
		if j > 0 {
			r := lastRune(t[:j])
			before = !wordRune(r)
		}
		if k := j + len(w); k < len(t) {
			r := firstRune(t[k:])
			after = !wordRune(r)
		}
		if before && after {
			return true
		}
		_, n := utf8.DecodeRuneInString(t[j:])
		i = j + n
	}
	return false
}

func lastRune(s string) rune {
	r, _ := utf8.DecodeLastRuneInString(s)
	return r
}

func firstRune(s string) rune {
	r, _ := utf8.DecodeRuneInString(s)
	return r
}

// Match returns the words found in text that apply to at least one of projects, in
// configuration order (nil if none).
func (m *Matcher) Match(text string, projects []string) []Word {
	if m.Empty() || text == "" || len(projects) == 0 {
		return nil
	}
	t := Fold(text)
	var out []Word
	for _, c := range m.words {
		if !appliesTo(c.w, projects) {
			continue
		}
		var hit bool
		if c.w.Mode == ModeContains {
			hit = strings.Contains(t, c.folded)
		} else {
			hit = wholeWord(t, c.folded)
		}
		if hit {
			out = append(out, c.w)
		}
	}
	return out
}

func appliesTo(w Word, projects []string) bool {
	if len(w.Projects) == 0 {
		return len(projects) > 0
	}
	for _, p := range projects {
		for _, q := range w.Projects {
			if p == q {
				return true
			}
		}
	}
	return false
}
