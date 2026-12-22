package redact

import (
	"regexp"
	"strings"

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

var (
	reEmail   = regexp.MustCompile(`[A-Za-z0-9._%+\-]+@[A-Za-z0-9\-]+(?:\.[A-Za-z0-9\-]+)*\.[A-Za-z]{2,}`)
	reIBAN    = regexp.MustCompile(`(?i)\b[a-z]{2}[0-9]{2}(?: ?[a-z0-9]){11,32}`)
	rePhoneIn = regexp.MustCompile(`\+[1-9][0-9 ().\-]{6,22}[0-9]`)
	reCard    = regexp.MustCompile(`\b[0-9](?:[ \-]?[0-9]){12,18}\b`)
	reTCKN    = regexp.MustCompile(`\b[1-9][0-9]{10}\b`)
	rePhoneTR = regexp.MustCompile(`(?:\b|\()0 ?\(?5[0-9]{2}\)?[ \-]?[0-9]{3}[ \-]?[0-9]{2}[ \-]?[0-9]{2}\b`)
)

// MaskText masks the enabled categories in s and returns the result and how many values
// were replaced. Every category needs its checksum where one exists (IBAN mod-97, TCKN,
// Luhn for cards), so ordinary numbers stay as they are.
func (c Config) MaskText(s string) (string, int) {
	if s == "" || len(c.Categories) == 0 {
		return s, 0
	}
	n := 0
	if c.has(CatEmail) {
		s = replace(s, reEmail, &n, func(string, string, int) (int, string) { return -1, TokEmail })
	}
	if c.has(CatIBAN) {
		s = replace(s, reIBAN, &n, func(m, _ string, _ int) (int, string) {
			// The pattern may run on into following words: keep the longest valid prefix.
			for end := len(m); end > 0; end-- {
				if m[end-1] == ' ' {
					continue
				}
				if validIBAN(strings.ReplaceAll(m[:end], " ", "")) {
					return end, TokIBAN
				}
			}
			return 0, ""
		})
	}
	if c.has(CatPhone) {
		s = replace(s, rePhoneIn, &n, func(m, _ string, _ int) (int, string) {
			if d := countDigits(m); d >= 8 && d <= 15 {
				return -1, TokPhone
			}
			return 0, ""
		})
	}
	if c.has(CatCard) {
		s = replace(s, reCard, &n, func(m, all string, at int) (int, string) {
			if at > 0 && all[at-1] == '+' { // an international phone number, not a card
				return 0, ""
			}
			if validLuhn(digitsOnly(m)) {
				return -1, TokCard
			}
			return 0, ""
		})
	}
	if c.has(CatTCKN) {
		s = replace(s, reTCKN, &n, func(m, _ string, _ int) (int, string) {
			if validTCKN(m) {
				return -1, TokTCKN
			}
			return 0, ""
		})
	}
	if c.has(CatPhone) {
		s = replace(s, rePhoneTR, &n, func(m, _ string, _ int) (int, string) {
			if strings.HasPrefix(m, "(") && !strings.Contains(m, ")") {
				return -1, "(" + TokPhone
			}
			return -1, TokPhone
		})
	}
	return s, n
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

func digitsOnly(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] >= '0' && s[i] <= '9' {
			b.WriteByte(s[i])
		}
	}
	return b.String()
}

func countDigits(s string) int { return len(digitsOnly(s)) }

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
func validTCKN(s string) bool {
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
func validLuhn(s string) bool {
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
