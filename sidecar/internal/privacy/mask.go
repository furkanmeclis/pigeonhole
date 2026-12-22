package privacy

import (
	"regexp"
	"sort"
	"strings"
	"unicode"

	"github.com/furkanmeclis/pigeonhole/sidecar/internal/model"
)

// Replacement tokens.
const (
	TokIBAN  = "[IBAN]"
	TokTCKN  = "[TCKN]"
	TokCard  = "[CARD]"
	TokPhone = "[PHONE]"
	TokEmail = "[EMAIL]"
)

// reEmail matches an e-mail address; local and domain parts may hold Unicode letters.
var reEmail = regexp.MustCompile(`[\p{L}\p{N}._%+\-]+@[\p{L}\p{N}\-]+(?:\.[\p{L}\p{N}\-]+)*\.\p{L}{2,}`)

// ibanLengths are the IBAN lengths of common countries; other countries need 15-34.
var ibanLengths = map[string]int{
	"AD": 24, "AE": 23, "AT": 20, "AZ": 28, "BA": 20, "BE": 16, "BG": 22, "BH": 22, "CH": 21, "CY": 28,
	"CZ": 24, "DE": 22, "DK": 18, "EE": 20, "ES": 24, "FI": 18, "FR": 27, "GB": 22, "GE": 22, "GR": 27,
	"HR": 21, "HU": 28, "IE": 22, "IL": 23, "IS": 26, "IT": 27, "JO": 30, "KW": 30, "KZ": 20, "LB": 28,
	"LI": 21, "LT": 20, "LU": 20, "LV": 21, "MC": 27, "MD": 24, "ME": 22, "MK": 19, "MT": 31, "NL": 18,
	"NO": 15, "PL": 28, "PS": 29, "PT": 25, "QA": 29, "RO": 24, "RS": 22, "SA": 24, "SE": 24, "SI": 19,
	"SK": 24, "SM": 27, "TN": 24, "TR": 26, "UA": 29, "XK": 20,
}

// MaskText masks the enabled categories in s and returns the result and how many values
// were replaced.
//
// Digits of any script are folded to ASCII before matching. A candidate is a run of digits
// that may be split by separators (spaces of any kind, . - / ( ) and dashes); letters next
// to a run do not stop it from matching. Within a run every window aligned to the digit
// groups is checked (TCKN checksum, Luhn for 13-19 digit cards, phone shapes) and, if one
// validates, the whole run is replaced by the token of the longest valid window. IBANs start
// at two letters and two digits and may contain separators between characters; the longest
// prefix passing the country length and mod-97 check is replaced.
func (c Config) MaskText(s string) (string, int) {
	if s == "" || len(c.Categories) == 0 {
		return s, 0
	}
	n := 0
	if c.has(CatEmail) {
		s = replace(s, reEmail, &n, func(string, string, int) (int, string) { return -1, TokEmail })
	}
	if !c.has(CatIBAN) && !c.has(CatTCKN) && !c.has(CatCard) && !c.has(CatPhone) {
		return s, n
	}
	orig := []rune(s)
	f := make([]rune, len(orig))
	anyDigit := false
	for i, r := range orig {
		f[i] = foldDigit(r)
		anyDigit = anyDigit || isD(f[i])
	}
	if !anyDigit {
		return s, n
	}
	blocked := make([]bool, len(f))
	var spans []span
	if c.has(CatIBAN) {
		for _, sp := range scanIBANs(f) {
			for k := sp.start; k < sp.end; k++ {
				blocked[k] = true
			}
			spans = append(spans, sp)
		}
	}
	spans = append(spans, c.scanRuns(f, blocked)...)
	if len(spans) == 0 {
		return s, n
	}
	sort.Slice(spans, func(i, j int) bool { return spans[i].start < spans[j].start })
	var b strings.Builder
	last := 0
	for _, sp := range spans {
		b.WriteString(string(orig[last:sp.start]))
		b.WriteString(sp.tok)
		last = sp.end
		n++
	}
	b.WriteString(string(orig[last:]))
	return b.String(), n
}

type span struct {
	start, end int // rune offsets, end exclusive
	tok        string
}

func isD(r rune) bool     { return r >= '0' && r <= '9' }
func isUpper(r rune) bool { return r >= 'A' && r <= 'Z' }
func isAlnum(r rune) bool { return isD(r) || isUpper(r) || r >= 'a' && r <= 'z' }

func isSep(r rune) bool {
	switch r {
	case '.', '-', '/', '(', ')':
		return true
	}
	return unicode.IsSpace(r) || unicode.Is(unicode.Pd, r)
}

// foldDigit maps a decimal digit of any script (Unicode Nd) to ASCII '0'-'9'; any other rune
// is returned as is. Every Nd range in the Unicode tables starts at a zero.
func foldDigit(r rune) rune {
	if r < 0x80 {
		return r
	}
	for _, rg := range unicode.Nd.R16 {
		if r >= rune(rg.Lo) && r <= rune(rg.Hi) {
			return '0' + (r-rune(rg.Lo))%10
		}
		if r < rune(rg.Lo) {
			return r
		}
	}
	for _, rg := range unicode.Nd.R32 {
		if r >= rune(rg.Lo) && r <= rune(rg.Hi) {
			return '0' + (r-rune(rg.Lo))%10
		}
	}
	return r
}

// scanIBANs finds IBANs in folded text.
func scanIBANs(f []rune) []span {
	var out []span
	pos := make([]int, 0, 34)
	for i := 0; i+3 < len(f); i++ {
		if !(isLetter(f[i]) && isLetter(f[i+1]) && isD(f[i+2]) && isD(f[i+3])) {
			continue
		}
		// collect up to 34 alphanumerics, allowing separator runs between them
		pos = pos[:0]
		j := i
		for j < len(f) && len(pos) < 34 {
			if isAlnum(f[j]) {
				pos = append(pos, j)
				j++
				continue
			}
			k := j
			for k < len(f) && isSep(f[k]) {
				k++
			}
			if k == j || k >= len(f) || !isAlnum(f[k]) {
				break
			}
			j = k
		}
		if l := longestIBAN(f, pos); l > 0 {
			out = append(out, span{i, pos[l-1] + 1, TokIBAN})
			i = pos[l-1]
		}
	}
	return out
}

func isLetter(r rune) bool { return isUpper(r) || r >= 'a' && r <= 'z' }

func upper(r rune) rune {
	if r >= 'a' && r <= 'z' {
		return r - 32
	}
	return r
}

// longestIBAN returns the length of the longest prefix of the characters at pos that is a
// valid IBAN (0 if none). The mod-97 remainder is computed incrementally.
func longestIBAN(f []rune, pos []int) int {
	if len(pos) < 15 {
		return 0
	}
	cc := string([]rune{upper(f[pos[0]]), upper(f[pos[1]])})
	want := ibanLengths[cc]
	for _, p := range pos[2:4] {
		if !isD(f[p]) {
			return 0
		}
	}
	// the header (country letters and check digits) is appended after the BBAN
	hdr := []int{int(upper(f[pos[0]])-'A') + 10, int(upper(f[pos[1]])-'A') + 10, int(f[pos[2]] - '0'), int(f[pos[3]] - '0')}
	rem, best := 0, 0
	for k := 4; k < len(pos); k++ {
		r := upper(f[pos[k]])
		if isD(r) {
			rem = (rem*10 + int(r-'0')) % 97
		} else {
			rem = (rem*100 + int(r-'A') + 10) % 97
		}
		l := k + 1
		if l < 15 || (want != 0 && l != want) {
			continue
		}
		t := rem
		for _, v := range hdr {
			if v >= 10 {
				t = (t*100 + v) % 97
			} else {
				t = (t*10 + v) % 97
			}
		}
		if t == 1 {
			best = l
		}
	}
	return best
}

// scanRuns finds digit runs outside blocked spans and returns the ones to mask.
func (c Config) scanRuns(f []rune, blocked []bool) []span {
	var out []span
	ok := func(i int) bool { return i < len(f) && !blocked[i] }
	for i := 0; i < len(f); {
		if !ok(i) || !isD(f[i]) {
			i++
			continue
		}
		start := i
		var digits []byte
		cum := []int{0} // digits before each group
		j := i
		for {
			for ok(j) && isD(f[j]) {
				digits = append(digits, byte(f[j]))
				j++
			}
			cum = append(cum, len(digits))
			k := j
			for ok(k) && isSep(f[k]) {
				k++
			}
			if k > j && ok(k) && isD(f[k]) {
				j = k
				continue
			}
			break
		}
		end := j
		// a phone number may begin with "+" and/or "(" (e.g. "+90 (532)", "(0532)")
		pre := start
		for pre > 0 && !blocked[pre-1] && (f[pre-1] == '(' || f[pre-1] == '+') {
			pre--
		}
		plus := false
		for k := pre; k < start; k++ {
			plus = plus || f[k] == '+'
		}
		if tok := c.bestWindow(digits, cum, plus); tok != "" {
			s := start
			if tok == TokPhone {
				s = pre
			}
			out = append(out, span{s, end, tok})
		}
		i = end
	}
	return out
}

// bestWindow checks every group-aligned window of a run; it returns the token of the longest
// valid one ("" if none). A run that is a single group is only checked as a whole. Windows
// are grown leftwards from each end group so the Luhn sum is updated per digit.
func (c Config) bestWindow(d []byte, cum []int, plus bool) string {
	best, tok := 0, ""
	try := func(l int, t string) {
		if l > best || (l == best && t == TokCard) {
			best, tok = l, t
		}
	}
	tckn, card, phone := c.has(CatTCKN), c.has(CatCard), c.has(CatPhone)
	groups := len(cum) - 1
	for b := groups - 1; b >= 0; b-- {
		end := cum[b+1]
		luhn, double := 0, false
		next := end // digits from next to end are already summed
		for a := b; a >= 0; a-- {
			lo := cum[a]
			if end-lo > 19 {
				break
			}
			for k := next - 1; k >= lo; k-- {
				v := int(d[k] - '0')
				if double {
					v *= 2
					if v > 9 {
						v -= 9
					}
				}
				luhn += v
				double = !double
			}
			next = lo
			w := d[lo:end]
			l := len(w)
			if l < 8 {
				continue
			}
			if tckn && l == 11 && validTCKN(w) {
				try(l, TokTCKN)
			}
			if card && l >= 13 && w[0] != '0' && luhn%10 == 0 {
				try(l, TokCard)
			}
			if phone && phoneShape(w, plus && a == 0) {
				try(l, TokPhone)
			}
		}
	}
	return tok
}

// phoneShape: international (+, 8-15 digits), Turkish mobile with country code (90 5xx …),
// with trunk prefix (05xx …) or bare (5xx …).
func phoneShape(w []byte, plus bool) bool {
	l := len(w)
	switch {
	case plus && l >= 8 && l <= 15:
		return true
	case l == 12 && w[0] == '9' && w[1] == '0' && w[2] == '5':
		return true
	case l == 11 && w[0] == '0' && w[1] == '5':
		return true
	case l == 10 && w[0] == '5':
		return true
	}
	return false
}

// replace runs fn on every match; fn returns how many bytes of the match to replace (-1 =
// all, 0 = none) and the replacement.
func replace(s string, re *regexp.Regexp, n *int, fn func(match, all string, at int) (int, string)) string {
	idx := re.FindAllStringIndex(s, -1)
	if idx == nil {
		return s
	}
	var b strings.Builder
	last := 0
	for _, m := range idx {
		end, tok := fn(s[m[0]:m[1]], s, m[0])
		if end == 0 {
			continue
		}
		if end < 0 {
			end = m[1] - m[0]
		}
		b.WriteString(s[last:m[0]])
		b.WriteString(tok)
		last = m[0] + end
		*n++
	}
	if last == 0 && b.Len() == 0 {
		return s
	}
	b.WriteString(s[last:])
	return b.String()
}

// validIBAN checks an IBAN without spaces: 15-34 characters, country letters, check digits,
// and the ISO 13616 mod-97 remainder 1.
func validIBAN(s string) bool {
	s = strings.ToUpper(s)
	if len(s) < 15 || len(s) > 34 {
		return false
	}
	for i := 0; i < len(s); i++ {
		ch := s[i]
		switch {
		case i < 2 && (ch < 'A' || ch > 'Z'):
			return false
		case i >= 2 && i < 4 && (ch < '0' || ch > '9'):
			return false
		case !(ch >= 'A' && ch <= 'Z' || ch >= '0' && ch <= '9'):
			return false
		}
	}
	r := s[4:] + s[:4]
	rem := 0
	for i := 0; i < len(r); i++ {
		ch := r[i]
		if ch >= '0' && ch <= '9' {
			rem = (rem*10 + int(ch-'0')) % 97
		} else {
			v := int(ch-'A') + 10
			rem = (rem*100 + v) % 97
		}
	}
	return rem == 1
}

// validTCKN checks a Turkish national id: 11 digits, first non-zero, both check digits.
func validTCKN[T ~string | ~[]byte](s T) bool {
	if len(s) != 11 || s[0] == '0' {
		return false
	}
	var d [11]int
	for i := 0; i < 11; i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
		d[i] = int(s[i] - '0')
	}
	odd := d[0] + d[2] + d[4] + d[6] + d[8]
	even := d[1] + d[3] + d[5] + d[7]
	if ((odd*7-even)%10+10)%10 != d[9] {
		return false
	}
	sum := 0
	for i := 0; i < 10; i++ {
		sum += d[i]
	}
	return sum%10 == d[10]
}

// validLuhn checks a 13-19 digit card number.
func validLuhn[T ~string | ~[]byte](s T) bool {
	if len(s) < 13 || len(s) > 19 {
		return false
	}
	sum := 0
	double := false
	for i := len(s) - 1; i >= 0; i-- {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
		v := int(s[i] - '0')
		if double {
			v *= 2
			if v > 9 {
				v -= 9
			}
		}
		sum += v
		double = !double
	}
	return sum%10 == 0
}

// MaskEvent returns ev with its text, media caption, quoted text and transcript masked, and
// how many values were replaced. Identifiers (ids, JIDs), timestamps and display names are
// never touched. ev itself and everything it points to are left unchanged: changed parts
// are copied.
func (c Config) MaskEvent(ev model.Event) (model.Event, int) {
	total := 0
	if t, n := c.MaskText(ev.Text); n > 0 {
		ev.Text, total = t, total+n
	}
	if ev.Media != nil {
		if t, n := c.MaskText(ev.Media.Caption); n > 0 {
			m := *ev.Media
			m.Caption = t
			ev.Media, total = &m, total+n
		}
	}
	if ev.Quoted != nil {
		if t, n := c.MaskText(ev.Quoted.Text); n > 0 {
			q := *ev.Quoted
			q.Text = t
			ev.Quoted, total = &q, total+n
		}
	}
	if ev.Transcript != nil {
		if t, n := c.MaskTranscript(*ev.Transcript); n > 0 {
			ev.Transcript, total = &t, total+n
		}
	}
	return ev, total
}

// MaskTranscript masks a transcript's text and segments (copying the segment slice).
func (c Config) MaskTranscript(t model.Transcript) (model.Transcript, int) {
	total := 0
	if s, n := c.MaskText(t.Text); n > 0 {
		t.Text, total = s, total+n
	}
	var segs []model.Segment
	for i, sg := range t.Segments {
		if s, n := c.MaskText(sg.Text); n > 0 {
			if segs == nil {
				segs = append([]model.Segment(nil), t.Segments...)
			}
			segs[i].Text, total = s, total+n
		}
	}
	if segs != nil {
		t.Segments = segs
	}
	return t, total
}
