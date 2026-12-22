package privacy

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/furkanmeclis/pigeonhole/sidecar/internal/ext"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/model"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/store"
)

var _ Settings = (*store.DB)(nil)

// tckn builds a checksum-valid national id from nine digits (test values only).
func tckn(first9 string) string {
	d := make([]int, 11)
	for i := 0; i < 9; i++ {
		d[i] = int(first9[i] - '0')
	}
	odd := d[0] + d[2] + d[4] + d[6] + d[8]
	even := d[1] + d[3] + d[5] + d[7]
	d[9] = ((odd*7-even)%10 + 10) % 10
	sum := 0
	for i := 0; i < 10; i++ {
		sum += d[i]
	}
	d[10] = sum % 10
	var b strings.Builder
	for _, x := range d {
		b.WriteString(strconv.Itoa(x))
	}
	return b.String()
}

func TestValidators(t *testing.T) {
	for _, s := range []string{"TR330006100519786457841326", "GB82WEST12345698765432", "DE89370400440532013000", "tr330006100519786457841326"} {
		if !validIBAN(s) {
			t.Errorf("valid iban %s", s)
		}
	}
	for _, s := range []string{"TR330006100519786457841327", "GB82WEST1234569876543", "XX00", "TR33000610051978645784132A"} {
		if validIBAN(s) {
			t.Errorf("invalid iban %s", s)
		}
	}
	id := tckn("123456789")
	if !validTCKN(id) {
		t.Fatalf("generated %s", id)
	}
	bad := id[:10] + strconv.Itoa((int(id[10]-'0')+1)%10)
	for _, s := range []string{bad, "0" + id[1:], "1234567890", id + "1"} {
		if validTCKN(s) {
			t.Errorf("invalid tckn %s", s)
		}
	}
	for _, s := range []string{"4111111111111111", "5555555555554444", "378282246310005", "4012888888881881"} {
		if !validLuhn(s) {
			t.Errorf("valid card %s", s)
		}
	}
	for _, s := range []string{"4111111111111112", "1234567890123"} {
		if validLuhn(s) {
			t.Errorf("invalid card %s", s)
		}
	}
}

func all() Config {
	c := Default()
	c.Enabled = true
	c.Categories = []string{CatIBAN, CatTCKN, CatCard, CatPhone, CatEmail}
	return c
}

func TestMaskText(t *testing.T) {
	id := tckn("987654321")
	cases := []struct{ in, want string }{
		{"IBAN: TR33 0006 1005 1978 6457 8413 26, thanks", "IBAN: [IBAN], thanks"},
		{"GB82WEST12345698765432.", "[IBAN]."},
		{"send to TR330006100519786457841326 ABC please", "send to [IBAN] ABC please"},
		{"bad TR330006100519786457841327", "bad TR330006100519786457841327"},
		{"kimlik " + id + " tamam", "kimlik [TCKN] tamam"},
		{"not an id 12345678901", "not an id 12345678901"},
		{"card 4111 1111 1111 1111 exp 12/28", "card [CARD] exp 12/28"},
		{"card 4111-1111-1111-1112", "card 4111-1111-1111-1112"},
		{"order 1234567890123", "order 1234567890123"},
		{"call +90 532 123 45 67 or 0532 123 45 67", "call [PHONE] or [PHONE]"},
		{"+44 20 7946 0958", "[PHONE]"},
		{"mail me: ali.veli+x@example.com.", "mail me: [EMAIL]."},
		{"https://bank.example/pay?iban=TR330006100519786457841326&x=1", "https://bank.example/pay?iban=[IBAN]&x=1"},
		{"price 1500 TL at 14:30 on 2026-12-22", "price 1500 TL at 14:30 on 2026-12-22"},
	}
	c := all()
	for _, tc := range cases {
		got, _ := c.MaskText(tc.in)
		if got != tc.want {
			t.Errorf("%q → %q, want %q", tc.in, got, tc.want)
		}
	}
	if _, n := c.MaskText("TR330006100519786457841326 and 4111111111111111 and x@y.io"); n != 3 {
		t.Fatalf("count %d", n)
	}
}

func TestDefaultCategories(t *testing.T) {
	c := Default()
	c.Enabled = true
	got, n := c.MaskText("4111111111111111 +905321234567 a@b.co")
	if got != "[CARD] +905321234567 a@b.co" || n != 1 {
		t.Fatalf("%q %d", got, n)
	}
}

func TestMaskEventDoesNotTouchOriginal(t *testing.T) {
	c := all()
	ev := model.Event{ID: "4111111111111111", Chat: "905321234567@s.whatsapp.net", Sender: "905321234567@s.whatsapp.net",
		SenderName: "a@b.co", ChatName: "Ali", Type: "image", Text: "x@y.io",
		Media:      &model.Media{Kind: "image", Caption: "card 4111111111111111"},
		Quoted:     &model.Quoted{ID: "Q1", Text: "TR330006100519786457841326", Sender: "905321234567@s.whatsapp.net"},
		Transcript: &model.Transcript{Status: "done", Text: "+905321234567", Segments: []model.Segment{{Text: "a@b.co"}, {Text: "hi"}}}}
	orig := ev
	origMedia, origQuoted, origT := *ev.Media, *ev.Quoted, *ev.Transcript
	origSeg := append([]model.Segment(nil), ev.Transcript.Segments...)
	out, n := c.MaskEvent(ev)
	if n != 5 {
		t.Fatalf("count %d", n)
	}
	if out.Text != "[EMAIL]" || out.Media.Caption != "card [CARD]" || out.Quoted.Text != "[IBAN]" ||
		out.Transcript.Text != "[PHONE]" || out.Transcript.Segments[0].Text != "[EMAIL]" || out.Transcript.Segments[1].Text != "hi" {
		t.Fatalf("%+v %+v %+v %+v", out, out.Media, out.Quoted, out.Transcript)
	}
	// ids, JIDs and names are never masked
	if out.ID != orig.ID || out.Chat != orig.Chat || out.Sender != orig.Sender || out.SenderName != "a@b.co" || out.Quoted.Sender != orig.Quoted.Sender {
		t.Fatalf("identifiers changed: %+v", out)
	}
	if !reflect.DeepEqual(*ev.Media, origMedia) || !reflect.DeepEqual(*ev.Quoted, origQuoted) || ev.Transcript.Text != origT.Text ||
		!reflect.DeepEqual(ev.Transcript.Segments, origSeg) || ev.Text != orig.Text {
		t.Fatal("original event mutated")
	}
	// nothing to mask: the very same value comes back
	plain := model.Event{ID: "1", Text: "hello", Media: &model.Media{Caption: "x"}}
	if got, n := c.MaskEvent(plain); n != 0 || got.Media != plain.Media {
		t.Fatal("unchanged event copied")
	}
}

func TestConfigValidateAndApplies(t *testing.T) {
	c := Default()
	if c.Enabled || !reflect.DeepEqual(c.Categories, []string{CatIBAN, CatTCKN, CatCard}) {
		t.Fatalf("%+v", c)
	}
	if c.Applies([]string{"p1"}) {
		t.Fatal("off applies")
	}
	c.Enabled = true
	if !c.Applies([]string{"p1"}) || c.Applies(nil) {
		t.Fatal("all projects")
	}
	c.Projects = []string{"p2"}
	if c.Applies([]string{"p1"}) || !c.Applies([]string{"p1", "p2"}) {
		t.Fatal("selected projects")
	}
	for _, tc := range []struct {
		c    Config
		want string
	}{
		{Config{Categories: []string{"ssn"}}, `categories: unknown category "ssn"`},
		{Config{Categories: []string{"iban", "iban"}}, `categories: duplicate "iban"`},
		{Config{Projects: []string{""}}, "projects: invalid project id"},
	} {
		if err := tc.c.Validate(); err == nil || err.Error() != tc.want {
			t.Errorf("%+v: %v", tc.c, err)
		}
	}
}

type failSettings struct{ v string }

func (f failSettings) GetSetting(context.Context, string) (string, bool, error) {
	if f.v == "" {
		return "", false, errors.New("disk")
	}
	return f.v, true, nil
}
func (failSettings) SetSetting(context.Context, string, string) error { return nil }

func TestLoadSaveAndFailClosed(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if c := Load(ctx, db); !reflect.DeepEqual(c, Default()) {
		t.Fatalf("missing → default %+v", c)
	}
	c := Default()
	c.Enabled, c.Categories = true, []string{CatEmail}
	if err := Save(ctx, db, c); err != nil {
		t.Fatal(err)
	}
	if got := Load(ctx, db); !reflect.DeepEqual(got, c) {
		t.Fatalf("%+v", got)
	}
	if err := Save(ctx, db, Config{Categories: []string{"x"}}); err == nil {
		t.Fatal("invalid saved")
	}
	// unreadable or corrupt settings: mask everything everywhere (fail closed)
	for _, s := range []failSettings{{""}, {"{not json"}, {`{"enabled":true,"categories":["bogus"]}`}} {
		got := Load(ctx, s)
		if !got.Enabled || len(got.Projects) != 0 || len(got.Categories) != 5 {
			t.Fatalf("%q: %+v", s.v, got)
		}
	}
	if l := ext.List(ctx, db); len(l) != 1 || l[0].ID != "transcribe" {
		t.Fatalf("masking is a core setting, not an extension: %+v", l)
	}
}

func TestLoadReadsLegacyKeyOnce(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.SetSetting(ctx, "ext_redact", `{"enabled":true,"projects":[],"categories":["iban"]}`); err != nil {
		t.Fatal(err)
	}
	if c := Load(ctx, db); !c.Enabled || len(c.Categories) != 1 {
		t.Fatalf("legacy setting not read: %+v", c)
	}
	if err := Save(ctx, db, Default()); err != nil {
		t.Fatal(err)
	}
	if c := Load(ctx, db); c.Enabled {
		t.Fatal("the new key wins once written")
	}
}
