package wa

import (
	"errors"
	"testing"

	waBinary "go.mau.fi/whatsmeow/binary"
	"go.mau.fi/whatsmeow/types"
)

func TestCleanUsername(t *testing.T) {
	for in, want := range map[string]string{
		"demo.user":               "demo.user",
		" @demo_user1 ":           "demo_user1",
		"\u202a@demo_user1\u202c": "demo_user1",
	} {
		if got, err := cleanUsername(in); err != nil || got != want {
			t.Errorf("%q: got %q, %v", in, got, err)
		}
	}
	for _, in := range []string{"", "@", "ab", "905550000011", "+905550000011", "demo user", "demo@user", "1@lid", "çiçek"} {
		if got, err := cleanUsername(in); !errors.Is(err, ErrBadUsername) {
			t.Errorf("%q: got %q, %v", in, got, err)
		}
	}
}

func TestUsernameQueryKey(t *testing.T) {
	contact := func(n waBinary.Node) waBinary.Attrs {
		return n.GetChildByTag("list", "user", "contact").Attrs
	}
	if a := contact(usernameQuery("1", "demo.user", "")); a["username"] != "demo.user" || a["pin"] != nil {
		t.Errorf("without key: %v", a)
	}
	if a := contact(usernameQuery("1", "demo.user", "1234")); a["pin"] != "1234" {
		t.Errorf("with key: %v", a)
	}
}

func TestParseUsernameResult(t *testing.T) {
	lid := types.NewJID("100000000000011", types.HiddenUserServer)
	pn := types.NewJID("905550000011", types.DefaultUserServer)
	user := func(attrs, contact waBinary.Attrs, children ...waBinary.Node) waBinary.Node {
		return waBinary.Node{Tag: "user", Attrs: attrs, Content: []waBinary.Node{{Tag: "contact", Attrs: contact, Content: children}}}
	}
	answer := func(users ...waBinary.Node) *waBinary.Node {
		return &waBinary.Node{Tag: "iq", Content: []waBinary.Node{{Tag: "usync", Content: []waBinary.Node{{Tag: "list", Content: users}}}}}
	}
	in := waBinary.Attrs{"type": "in"}

	if l, p, err := parseUsernameResult(answer(user(waBinary.Attrs{"jid": lid}, in))); err != nil || l != lid || !p.IsEmpty() {
		t.Errorf("hidden number: %v %v %v", l, p, err)
	}
	if l, p, err := parseUsernameResult(answer(user(waBinary.Attrs{"jid": lid, "pn_jid": pn}, in))); err != nil || l != lid || p != pn {
		t.Errorf("known number: %v %v %v", l, p, err)
	}
	for name, c := range map[string]struct {
		node *waBinary.Node
		want error
	}{
		"no user":      {answer(), ErrUsernameNotFound},
		"out":          {answer(user(nil, waBinary.Attrs{"type": "out"})), ErrUsernameNotFound},
		"key required": {answer(user(nil, in)), ErrUsernameKey},
	} {
		if _, _, err := parseUsernameResult(c.node); !errors.Is(err, c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	for name, n := range map[string]*waBinary.Node{
		"empty iq":  {Tag: "iq"},
		"two users": answer(user(waBinary.Attrs{"jid": lid}, in), user(waBinary.Attrs{"jid": lid}, in)),
		"refused":   answer(user(waBinary.Attrs{"jid": lid}, nil, waBinary.Node{Tag: "error", Attrs: waBinary.Attrs{"code": "429"}})),
	} {
		if l, p, err := parseUsernameResult(n); err == nil {
			t.Errorf("%s: accepted %v %v", name, l, p)
		}
	}
}
