package privacy

import (
	"strings"
	"testing"
	"time"
)

// Every bypass found in the leak review, plus values that must stay.
func TestMaskBypasses(t *testing.T) {
	c := all()
	id := "10000000146" // checksum-valid test value
	if !validTCKN(id) {
		t.Fatal("test id invalid")
	}
	masked := []struct{ in, want string }{
		{"١٠٠٠٠٠٠٠١٤٦", "[TCKN]"},
		{"１０００００００１４６", "[TCKN]"},
		{"۱۰۰۰۰۰۰۰۱۴۶", "[TCKN]"},
		{"100 000 001 46", "[TCKN]"},
		{"100.000.001.46", "[TCKN]"},
		{"100-000-001-46", "[TCKN]"},
		{"1-0-0-0-0-0-0-0-1-4-6", "[TCKN]"},
		{"100\u00a0000\u2009001 46", "[TCKN]"},
		{"tc10000000146", "tc[TCKN]"},
		{"a10000000146", "a[TCKN]"},
		{"kimlik no: 10000000146.", "kimlik no: [TCKN]."},
		{"kart4111111111111111", "kart[CARD]"},
		{"4111111111111111tl", "[CARD]tl"},
		{"4111.1111.1111.1111", "[CARD]"},
		{"4111/1111/1111/1111", "[CARD]"},
		{"4111  1111  1111  1111", "[CARD]"},
		{"4111 1111 1111 1111 1111 1111", "[CARD]"},
		{"٤١١١ ١١١١ ١١١١ ١١١١", "[CARD]"},
		{"TR33-0006-1005-1978-6457-8413-26", "[IBAN]"},
		{"TR33.0006.1005.1978.6457.8413.26", "[IBAN]"},
		{"TR33  0006 1005 1978 6457 8413 26", "[IBAN]"},
		{"ibanTR330006100519786457841326", "iban[IBAN]"},
		{"iban: tr33 0006 1005 1978 6457 8413 26 gönder", "iban: [IBAN] gönder"},
		{"GB82 WEST 1234 5698 7654 32", "[IBAN]"},
		{"905321234567", "[PHONE]"},
		{"5321234567", "[PHONE]"},
		{"0532 123 45 67", "[PHONE]"},
		{"(0532) 123 45 67", "[PHONE]"},
		{"+90 (532) 123-45-67", "[PHONE]"},
		{"ali.veli@şirket.com.tr", "[EMAIL]"},
		{"çağrı@örnek.com", "[EMAIL]"},
	}
	for _, tc := range masked {
		if got, _ := c.MaskText(tc.in); got != tc.want {
			t.Errorf("%q → %q, want %q", tc.in, got, tc.want)
		}
	}
	kept := []string{
		"22.12.2026", "2026-12-22 14:30", "14:30", "1.250,50 TL", "1.250.000,00", "fiyat 1500",
		"sipariş 12345678901", "order 1234567890123", "ref 4111111111111112", "12 34 56", "3 adet",
		"TR330006100519786457841327", "v1.2.3", "100 000 001 47",
	}
	for _, s := range kept {
		if got, n := c.MaskText(s); got != s || n != 0 {
			t.Errorf("%q masked as %q", s, got)
		}
	}
}

func TestMaskPhoneOffKeepsPhones(t *testing.T) {
	c := Default()
	c.Enabled = true
	for _, s := range []string{"905321234567", "5321234567", "0532 123 45 67", "+90 532 123 45 67"} {
		if got, _ := c.MaskText(s); got != s {
			t.Errorf("%q → %q with phone off", s, got)
		}
	}
}

func TestMaskAdversarialInputIsFast(t *testing.T) {
	c := all()
	parts := []string{"1 ", "TR33 ", "4-", "a@", "١ ", "aa00", "５"}
	var b strings.Builder
	for i := 0; b.Len() < 300*1024; i++ {
		b.WriteString(parts[i%len(parts)])
	}
	in := b.String()
	for _, s := range []string{in, strings.Repeat("1 ", 150*1024), strings.Repeat("TR330006", 40*1024), strings.Repeat("4", 300*1024)} {
		start := time.Now()
		c.MaskText(s)
		if d := time.Since(start); d > raceSlowdown*200*time.Millisecond {
			t.Fatalf("%d bytes took %v", len(s), d)
		}
	}
}
