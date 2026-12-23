package gate

import (
	"context"
	"testing"
)

const (
	memberLID = "100000000000011@lid"
	memberPN  = "905550000011@s.whatsapp.net"
	otherLID  = "100000000000022@lid"
	otherPN   = "905550000022@s.whatsapp.net"
)

// A contact with a hidden number is on the allow-list by LID. Nobody else gets in through it.
func TestGate_LIDMember(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, map[string][]string{memberLID: {"p1"}})
	lid, pn := jid(t, memberLID), jid(t, memberPN)

	if c, ok := f.g.Canonical(ctx, jid(t, "100000000000011:7@lid")); !ok || c != lid {
		t.Fatalf("canonical %v %v", c, ok)
	}
	if got := f.g.Projects(ctx, lid); len(got) != 1 || !f.g.CanSend([]string{"p1"}, lid) || f.g.CanSend([]string{"p2"}, lid) {
		t.Fatalf("member by LID: %v", got)
	}
	f.res.put(otherLID, otherPN)
	for _, s := range []string{memberPN, otherLID, otherPN, "100000000000033@lid", "100000000000011@s.whatsapp.net"} {
		if got := f.g.Projects(ctx, jid(t, s)); len(got) != 0 {
			t.Errorf("%s allowed: %v", s, got)
		}
	}

	// The number becomes known: same person, same key.
	f.res.put(memberLID, memberPN)
	for _, j := range []string{memberLID, memberPN} {
		if c, ok := f.g.Canonical(ctx, jid(t, j)); !ok || c != lid || len(f.g.Projects(ctx, c)) != 1 {
			t.Errorf("%s: canonical %v %v", j, c, ok)
		}
	}
	if got := f.g.Projects(ctx, jid(t, otherPN)); len(got) != 0 {
		t.Errorf("other number allowed: %v", got)
	}

	// Removed: denied by both addresses.
	f.idx.set(map[string][]string{}, nil)
	if err := f.g.Reload(ctx); err != nil {
		t.Fatal(err)
	}
	if len(f.g.Projects(ctx, lid)) != 0 || len(f.g.Projects(ctx, pn)) != 0 {
		t.Error("allowed after removal")
	}
}

// Contacts added by number keep their key, whatever else is on the allow-list.
func TestGate_ListedNumberWinsOverLID(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, map[string][]string{memberLID: {"p1"}, memberPN: {"p2"}})
	f.res.put(memberLID, memberPN)
	for _, s := range []string{memberLID, memberPN} {
		if c, ok := f.g.Canonical(ctx, jid(t, s)); !ok || c != jid(t, memberPN) {
			t.Errorf("%s: %v %v", s, c, ok)
		}
	}
}
