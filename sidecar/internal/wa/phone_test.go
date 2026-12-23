package wa

import (
	"errors"
	"testing"
)

func TestPhoneDigits(t *testing.T) {
	const want = "905550000011"
	for _, in := range []string{
		"+905550000011",
		"905550000011",
		" +90 (555) 000-00-11 ",
		"90 555 000 00 11",
		"90.555.000.00.11",
		"\u202a905550000011\u202c",
		"\u202a+90 555 000 00 11\u202c",
		"\u200e90\u00a0555\u202f000\u00a000\u00a011\ufeff",
		"+90 555\u2011000\u201300\u201311",
	} {
		if got, err := phoneDigits(in); err != nil || got != want {
			t.Errorf("%q: got %q, %v", in, got, err)
		}
	}
	// Short international numbers are fine when the "+" makes the country code explicit.
	if got, err := phoneDigits("+4755500011"); err != nil || got != "4755500011" {
		t.Errorf("short with plus: got %q, %v", got, err)
	}
}

func TestPhoneDigits_Refused(t *testing.T) {
	for _, in := range []string{
		"",
		"+",
		"05550000011", // local, trunk prefix
		"+05550000011",
		"00905550000011",
		"\u202a05550000011\u202c",
		"5550000011", // local, no country code: would be read as +55
		"555 000 00 11",
		"+12345",
		"+1234567890123456",
		"90+5550000011",
		"++905550000011",
		"90555000001a",
		"905550000011,905550000012",
	} {
		if got, err := phoneDigits(in); !errors.Is(err, ErrBadNumber) {
			t.Errorf("%q: got %q, %v", in, got, err)
		}
	}
}
