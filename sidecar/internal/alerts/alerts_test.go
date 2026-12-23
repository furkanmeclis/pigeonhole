package alerts

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/furkanmeclis/pigeonhole/sidecar/internal/ext"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/model"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/store"
)

func TestFold(t *testing.T) {
	for in, want := range map[string]string{
		"İSTANBUL":          "istanbul",
		"Işık":              "isik",
		"ŞİKAYET  ediyorum": "sikayet ediyorum",
		"Çağrı Ödeme Ücret": "cagri odeme ucret",
		"Café\u0301":        "cafe",
		"naïve résumé":      "naive resume",
		"  acil\tdurum  ":   "acil durum",
	} {
		if got := Fold(in); got != want {
			t.Errorf("Fold(%q) = %q, want %q", in, got, want)
		}
	}
}

func cfg(words ...Word) Config {
	c := Default()
	c.Enabled = true
	c.Words = words
	return c
}

func TestMatchWordAndContains(t *testing.T) {
	c := cfg(
		Word{ID: "kw_1", Text: "acil", Mode: ModeWord},
		Word{ID: "kw_2", Text: "şikayet", Mode: ModeContains},
		Word{ID: "kw_3", Text: "iade talebi", Mode: ModeWord},
		Word{ID: "kw_4", Text: "fatura", Mode: ModeWord, Projects: []string{"prj_b"}},
	)
	m := c.Matcher()
	cases := []struct {
		text     string
		projects []string
		want     []string
	}{
		{"ACİL dönüş lütfen", []string{"prj_a"}, []string{"acil"}},
		{"acilen", []string{"prj_a"}, nil},                       // whole word
		{"Acil!", []string{"prj_a"}, []string{"acil"}},           // punctuation is a boundary
		{"sikayetçiyim", []string{"prj_a"}, []string{"şikayet"}}, // contains, folded
		{"İADE   TALEBİ var", []string{"prj_a"}, []string{"iade talebi"}},
		{"fatura gelmedi", []string{"prj_a"}, nil}, // other project only
		{"fatura gelmedi", []string{"prj_a", "prj_b"}, []string{"fatura"}},
		{"acil fatura", []string{"prj_b"}, []string{"acil", "fatura"}},
		{"", []string{"prj_a"}, nil},
	}
	for _, tc := range cases {
		got := m.Match(tc.text, tc.projects)
		var texts []string
		for _, w := range got {
			texts = append(texts, w.Text)
		}
		if !reflect.DeepEqual(texts, tc.want) {
			t.Errorf("Match(%q, %v) = %v, want %v", tc.text, tc.projects, texts, tc.want)
		}
	}
	if got := cfg().Matcher().Match("acil", []string{"p"}); got != nil {
		t.Fatal(got)
	}
	off := c
	off.Enabled = false
	if got := off.Matcher().Match("acil", []string{"p"}); got != nil {
		t.Fatal("disabled config matched")
	}
}

func TestValidate(t *testing.T) {
	ok := cfg(Word{ID: "kw_1", Text: "acil", Mode: ModeWord})
	if err := ok.Validate(); err != nil {
		t.Fatal(err)
	}
	bad := map[string]Config{
		"words: text is empty":         cfg(Word{ID: "kw_1", Text: "  ", Mode: ModeWord}),
		"words: text is too long":      cfg(Word{ID: "kw_1", Text: strings.Repeat("a", 101), Mode: ModeWord}),
		`words: unknown mode "regex"`:  cfg(Word{ID: "kw_1", Text: "a", Mode: "regex"}),
		"words: invalid id":            cfg(Word{ID: "x", Text: "a", Mode: ModeWord}),
		`words: duplicate id "kw_1"`:   cfg(Word{ID: "kw_1", Text: "a", Mode: ModeWord}, Word{ID: "kw_1", Text: "b", Mode: ModeWord}),
		`words: duplicate word "acil"`: cfg(Word{ID: "kw_1", Text: "ACİL", Mode: ModeWord}, Word{ID: "kw_2", Text: "acil", Mode: ModeWord}),
		"words: invalid project id":    cfg(Word{ID: "kw_1", Text: "a", Mode: ModeWord, Projects: []string{""}}),
	}
	for want, c := range bad {
		if err := c.Validate(); err == nil || err.Error() != want {
			t.Errorf("Validate = %v, want %q", err, want)
		}
	}
	many := cfg()
	for i := 0; i <= MaxWords; i++ {
		many.Words = append(many.Words, Word{Text: strings.Repeat("a", i+1), Mode: ModeWord})
	}
	many.AssignIDs()
	if err := many.Validate(); err == nil || err.Error() != "words: at most 100" {
		t.Fatal(err)
	}
}

func TestAssignIDs(t *testing.T) {
	c := cfg(Word{Text: "a"}, Word{ID: "kw_keep", Text: "b", Mode: ModeContains})
	c.AssignIDs()
	if !strings.HasPrefix(c.Words[0].ID, "kw_") || c.Words[0].Mode != ModeWord || c.Words[1].ID != "kw_keep" {
		t.Fatalf("%+v", c.Words)
	}
	if c.Words[0].Projects == nil {
		t.Fatal("nil projects")
	}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
}

type memSettings struct {
	mu  sync.Mutex
	m   map[string]string
	err error
}

func (s *memSettings) GetSetting(_ context.Context, k string) (string, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return "", false, s.err
	}
	v, ok := s.m[k]
	return v, ok, nil
}

func (s *memSettings) SetSetting(_ context.Context, k, v string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.m[k] = v
	return nil
}

var _ Settings = (*memSettings)(nil)

func TestLoadSave(t *testing.T) {
	ctx := context.Background()
	s := &memSettings{m: map[string]string{}}
	if c := Load(ctx, s); c.Enabled || !c.Notify || len(c.Words) != 0 {
		t.Fatalf("default %+v", c)
	}
	c := cfg(Word{ID: "kw_1", Text: "acil", Mode: ModeWord, Projects: []string{}})
	if err := Save(ctx, s, c); err != nil {
		t.Fatal(err)
	}
	if got := Load(ctx, s); !reflect.DeepEqual(got, c) {
		t.Fatalf("got %+v", got)
	}
	s.m[SettingKey] = "{corrupt"
	if Load(ctx, s).Enabled {
		t.Fatal("corrupt config must read as off")
	}
	s.err = errors.New("db")
	if Load(ctx, s).Enabled {
		t.Fatal("unreadable config must read as off")
	}
	if err := Save(ctx, &memSettings{m: map[string]string{}}, cfg(Word{ID: "bad", Text: "a"})); err == nil {
		t.Fatal("invalid config saved")
	}
	for _, e := range ext.List(ctx, &memSettings{m: map[string]string{}}) {
		if e.ID == "keywords" {
			t.Fatal("keyword alerts are a core feature, not an extension")
		}
	}
}

// ---------------------------------------------------------------------------
// Alerter

type pub struct {
	ev       model.Event
	projects []string
}

type fakeHub struct {
	mu   sync.Mutex
	pubs []pub
}

func (h *fakeHub) Publish(ev model.Event, projects []string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.pubs = append(h.pubs, pub{ev, append([]string(nil), projects...)})
}

type fakeAudit struct {
	mu      sync.Mutex
	entries []store.Entry
}

func (a *fakeAudit) Audit(_ context.Context, e store.Entry) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.entries = append(a.entries, e)
	return nil
}

type notice struct{ chat, keyword string }

func newAlerter(c Config) (*Alerter, *fakeHub, *fakeAudit, *[]notice, *time.Time) {
	hub, au := &fakeHub{}, &fakeAudit{}
	now := time.Unix(1_800_000_000, 0)
	var notes []notice
	a := NewAlerter(hub, au, func() time.Time { return now })
	a.SetNotifier(func(chat, keyword string) { notes = append(notes, notice{chat, keyword}) })
	a.Set(c)
	return a, hub, au, &notes, &now
}

func TestAlerterOffIsPassThrough(t *testing.T) {
	c := cfg(Word{ID: "kw_1", Text: "acil", Mode: ModeWord})
	c.Enabled = false
	a, hub, au, notes, _ := newAlerter(c)
	ev := model.Event{ID: "A", Chat: "905@s.whatsapp.net", Type: "text", Text: "acil"}
	a.Publish(ev, []string{"p1", "p2"})
	if len(hub.pubs) != 1 || hub.pubs[0].ev.Alert != nil || !reflect.DeepEqual(hub.pubs[0].projects, []string{"p1", "p2"}) {
		t.Fatalf("%+v", hub.pubs)
	}
	if len(au.entries) != 0 || len(*notes) != 0 {
		t.Fatal("off must not audit or notify")
	}
}

func TestAlerterSplitsByProjectAndNotifies(t *testing.T) {
	a, hub, au, notes, now := newAlerter(cfg(
		Word{ID: "kw_1", Text: "acil", Mode: ModeWord},
		Word{ID: "kw_2", Text: "fatura", Mode: ModeWord, Projects: []string{"p2"}},
	))
	ev := model.Event{ID: "A", Chat: "905@s.whatsapp.net", ChatName: "Ali", Type: "text", Text: "acil fatura"}
	a.Publish(ev, []string{"p1", "p2", "p3"})
	got := map[string][]string{}
	for _, p := range hub.pubs {
		var kw []string
		if p.ev.Alert != nil {
			kw = p.ev.Alert.Keywords
		}
		for _, pr := range p.projects {
			got[pr] = kw
		}
	}
	want := map[string][]string{"p1": {"acil"}, "p2": {"acil", "fatura"}, "p3": {"acil"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v", got)
	}
	if len(hub.pubs) != 2 {
		t.Fatalf("want one publish per alert set, got %d", len(hub.pubs))
	}
	if len(au.entries) != 1 {
		t.Fatalf("audit %+v", au.entries)
	}
	e := au.entries[0]
	if e.Action != "keyword.alert" || e.Target != "905@s.whatsapp.net" || e.Detail != "keywords=kw_1,kw_2" || strings.Contains(e.Detail, "acil") {
		t.Fatalf("audit %+v", e)
	}
	if len(*notes) != 1 || (*notes)[0] != (notice{"Ali", "acil"}) {
		t.Fatalf("notes %+v", *notes)
	}
	// throttled per chat for a minute
	a.Publish(model.Event{ID: "B", Chat: ev.Chat, ChatName: "Ali", Type: "text", Text: "acil"}, []string{"p1"})
	a.Publish(model.Event{ID: "C", Chat: "906@s.whatsapp.net", ChatName: "Ayşe", Type: "text", Text: "acil"}, []string{"p1"})
	if len(*notes) != 2 || (*notes)[1].chat != "Ayşe" {
		t.Fatalf("notes %+v", *notes)
	}
	*now = now.Add(time.Minute)
	a.Publish(model.Event{ID: "D", Chat: ev.Chat, ChatName: "Ali", Type: "text", Text: "acil"}, []string{"p1"})
	if len(*notes) != 3 {
		t.Fatalf("notes %+v", *notes)
	}
	if len(au.entries) != 4 {
		t.Fatalf("every alert is audited: %d", len(au.entries))
	}
	// the original event is never changed
	if ev.Alert != nil {
		t.Fatal("caller's event mutated")
	}
}

func TestAlerterNotifyToggleAndChatFallback(t *testing.T) {
	c := cfg(Word{ID: "kw_1", Text: "acil", Mode: ModeWord})
	c.Notify = false
	a, _, au, notes, _ := newAlerter(c)
	a.Publish(model.Event{ID: "A", Chat: "905@s.whatsapp.net", Type: "text", Text: "acil"}, []string{"p"})
	if len(*notes) != 0 || len(au.entries) != 1 {
		t.Fatal("notify off still notified, or no audit")
	}
	c.Notify = true
	a.Set(c)
	a.Publish(model.Event{ID: "B", Chat: "905@s.whatsapp.net", Type: "text", Text: "acil"}, []string{"p"})
	if len(*notes) != 1 || (*notes)[0].chat != "+905" {
		t.Fatalf("notes %+v", *notes)
	}
}

func TestAlerterTextSources(t *testing.T) {
	a, hub, _, _, _ := newAlerter(cfg(Word{ID: "kw_1", Text: "acil", Mode: ModeWord}))
	evs := []model.Event{
		{ID: "1", Chat: "c@g.us", Type: "image", Media: &model.Media{Kind: "image", Caption: "Acil bakın"}},
		{ID: "2", Chat: "c@g.us", Type: "transcript", Transcript: &model.Transcript{Status: "done", Text: "bu acil"}},
		{ID: "3", Chat: "c@g.us", Type: "edit", Text: "acil oldu"},
		{ID: "4", Chat: "c@g.us", Type: "text", Text: "normal", Quoted: &model.Quoted{ID: "x", Text: "acil"}},
		{ID: "5", Chat: "c@g.us", Type: "reaction", Reaction: &model.Reaction{TargetID: "1", Emoji: "👍"}},
	}
	for _, ev := range evs {
		a.Publish(ev, []string{"p"})
	}
	for i, p := range hub.pubs {
		has := p.ev.Alert != nil
		if want := i < 3; has != want {
			t.Errorf("event %s alert=%v want %v", p.ev.ID, has, want)
		}
	}
}

func TestAlerterHistoryTagsWithoutNotify(t *testing.T) {
	a, hub, au, notes, _ := newAlerter(cfg(Word{ID: "kw_1", Text: "acil", Mode: ModeWord}))
	a.PublishHistory(model.Event{ID: "A", Chat: "905@s.whatsapp.net", Type: "text", Text: "acil"}, []string{"p"})
	if hub.pubs[0].ev.Alert == nil || len(au.entries) != 0 || len(*notes) != 0 {
		t.Fatal("history: tagged, but neither audited nor notified")
	}
	if al := a.AlertFor(model.Event{Type: "text", Text: "ACİL"}, "p"); al == nil || al.Keywords[0] != "acil" {
		t.Fatalf("%+v", al)
	}
}

func TestAlerterActive(t *testing.T) {
	a, _, _, _, _ := newAlerter(cfg(Word{ID: "kw_1", Text: "acil", Mode: ModeWord, Projects: []string{"p2"}}))
	if a.Active([]string{"p1"}) || !a.Active([]string{"p1", "p2"}) {
		t.Fatal("Active must follow the words' projects")
	}
	a.Set(Default())
	if a.Active([]string{"p2"}) {
		t.Fatal("off is never active")
	}
}
