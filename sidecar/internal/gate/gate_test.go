package gate

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"sync"
	"testing"
	"time"

	"go.mau.fi/whatsmeow/types"

	"github.com/furkanmeclis/pigeonhole/sidecar/internal/model"
)

const (
	pnA   = "905321234567@s.whatsapp.net"
	lidA  = "123456789012345@lid"
	pnB   = "905559876543@s.whatsapp.net"
	lidB  = "987654321098765@lid"
	grp   = "120363000000000001@g.us"
	other = "905550000000@s.whatsapp.net"
)

func jid(t *testing.T, s string) types.JID {
	t.Helper()
	j, err := types.ParseJID(s)
	if err != nil {
		t.Fatalf("parse %q: %v", s, err)
	}
	return j
}

// fakeIdx is a swappable membership index.
type fakeIdx struct {
	mu  sync.Mutex
	m   map[string][]string
	err error
}

func (f *fakeIdx) set(m map[string][]string, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.m, f.err = m, err
}

func (f *fakeIdx) load(context.Context) (map[string][]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return nil, f.err
	}
	out := map[string][]string{}
	for k, v := range f.m {
		out[k] = append([]string(nil), v...)
	}
	return out, nil
}

// fakeResolver maps LID strings to PN strings.
type fakeResolver struct {
	mu sync.Mutex
	m  map[string]string
}

func (f *fakeResolver) put(lid, pn string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.m[lid] = pn
}

func (f *fakeResolver) PNForLID(_ context.Context, lid types.JID) (types.JID, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	pn, ok := f.m[lid.ToNonAD().String()]
	if !ok {
		return types.JID{}, ErrUnknownLID
	}
	return types.ParseJID(pn)
}

type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

type fixture struct {
	g   *Gate
	idx *fakeIdx
	res *fakeResolver
	clk *fakeClock
}

func newFixture(t *testing.T, m map[string][]string) fixture {
	t.Helper()
	f := fixture{
		idx: &fakeIdx{m: m},
		res: &fakeResolver{m: map[string]string{lidA: pnA}},
		clk: &fakeClock{t: time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)},
	}
	f.g = New(f.idx.load, f.res, WithClock(f.clk.now))
	if err := f.g.Reload(context.Background()); err != nil {
		t.Fatal(err)
	}
	return f
}

func defaultIndex() map[string][]string {
	return map[string][]string{
		pnA: {"p1"},
		grp: {"p2"},
	}
}

func TestGate_ContactAllowed(t *testing.T) {
	f := newFixture(t, defaultIndex())
	got := f.g.Projects(context.Background(), jid(t, pnA))
	if !reflect.DeepEqual(got, []string{"p1"}) {
		t.Fatalf("Projects(pnA) = %v, want [p1]", got)
	}
}

func TestGate_Unlisted_Denied(t *testing.T) {
	f := newFixture(t, defaultIndex())
	if got := f.g.Projects(context.Background(), jid(t, other)); len(got) != 0 {
		t.Fatalf("unlisted chat allowed: %v", got)
	}
}

func TestGate_PNAndLIDSameChat(t *testing.T) {
	f := newFixture(t, defaultIndex())
	ctx := context.Background()
	c, ok := f.g.Canonical(ctx, jid(t, lidA))
	if !ok || c.String() != pnA {
		t.Fatalf("Canonical(lidA) = %v,%v want %s,true", c, ok, pnA)
	}
	if got := f.g.Projects(ctx, jid(t, lidA)); !reflect.DeepEqual(got, []string{"p1"}) {
		t.Fatalf("Projects(lidA) = %v, want [p1]", got)
	}
	if !f.g.CanSend([]string{"p1"}, jid(t, lidA)) {
		t.Fatal("CanSend via LID of allowed contact = false")
	}
}

func TestGate_UnknownLID_HeldNotAllowed(t *testing.T) {
	f := newFixture(t, defaultIndex())
	ctx := context.Background()
	lb := jid(t, lidB)
	if _, ok := f.g.Canonical(ctx, lb); ok {
		t.Fatal("unknown LID canonicalized")
	}
	if got := f.g.Projects(ctx, lb); len(got) != 0 {
		t.Fatalf("unknown LID allowed: %v", got)
	}
	if f.g.CanSend([]string{"p1", "p2"}, lb) {
		t.Fatal("CanSend to unknown LID = true")
	}
	f.g.Hold(model.Event{ID: "m1", Chat: lidB, Sender: lidB}, lb)
	if out := f.g.Release(ctx); len(out) != 0 {
		t.Fatalf("held event released while LID unknown: %v", out)
	}
	if n := f.g.HeldCount(); n != 1 {
		t.Fatalf("HeldCount = %d, want 1", n)
	}
}

func TestGate_HeldReleasedWhenResolved(t *testing.T) {
	f := newFixture(t, map[string][]string{pnA: {"p1"}, pnB: {"p1"}})
	ctx := context.Background()
	lb := jid(t, lidB)
	f.g.Hold(model.Event{ID: "m1", Chat: lidB, Sender: lidB}, lb)
	f.g.Hold(model.Event{ID: "m2", Chat: lidB, Sender: lidB, FromMe: false}, lb)
	f.clk.add(5 * time.Minute)
	f.res.put(lidB, pnB)
	out := f.g.Release(ctx)
	if len(out) != 2 || out[0].ID != "m1" || out[1].ID != "m2" {
		t.Fatalf("Release = %+v, want m1,m2 in order", out)
	}
	for _, ev := range out {
		if ev.Chat != pnB || ev.Sender != pnB {
			t.Fatalf("event not rewritten to PN: %+v", ev)
		}
	}
	if n := f.g.HeldCount(); n != 0 {
		t.Fatalf("HeldCount after release = %d", n)
	}
}

func TestGate_HeldResolvedButNotAllowedDropped(t *testing.T) {
	f := newFixture(t, defaultIndex()) // pnB not listed
	ctx := context.Background()
	f.g.Hold(model.Event{ID: "m1", Chat: lidB, Sender: lidB}, jid(t, lidB))
	f.res.put(lidB, pnB)
	if out := f.g.Release(ctx); len(out) != 0 {
		t.Fatalf("unlisted resolved event released: %v", out)
	}
	if n := f.g.HeldCount(); n != 0 {
		t.Fatalf("HeldCount = %d, want 0 (dropped)", n)
	}
}

func TestGate_HeldDroppedAfter10m(t *testing.T) {
	f := newFixture(t, map[string][]string{pnB: {"p1"}})
	ctx := context.Background()
	lb := jid(t, lidB)
	f.g.Hold(model.Event{ID: "old", Chat: lidB, Sender: lidB}, lb)
	f.clk.add(9*time.Minute + 59*time.Second)
	f.g.Hold(model.Event{ID: "young", Chat: lidB, Sender: lidB}, lb)
	if out := f.g.Release(ctx); len(out) != 0 {
		t.Fatalf("released while unknown: %v", out)
	}
	if n := f.g.HeldCount(); n != 2 {
		t.Fatalf("HeldCount at 9m59s = %d, want 2", n)
	}
	f.clk.add(time.Second) // old is exactly 10m
	f.g.Release(ctx)
	if n := f.g.HeldCount(); n != 1 {
		t.Fatalf("HeldCount at 10m = %d, want 1", n)
	}
	// Even if it resolves later, the expired event must not come back.
	f.res.put(lidB, pnB)
	out := f.g.Release(ctx)
	if len(out) != 1 || out[0].ID != "young" {
		t.Fatalf("Release = %+v, want only young", out)
	}
}

func TestGate_GroupAllowedAllSenders(t *testing.T) {
	f := newFixture(t, defaultIndex())
	ctx := context.Background()
	if got := f.g.Projects(ctx, jid(t, grp)); !reflect.DeepEqual(got, []string{"p2"}) {
		t.Fatalf("Projects(grp) = %v", got)
	}
	// Decision is by chat; any sender in an allowed group passes, unlisted or unknown LID alike.
	for _, sender := range []string{other, lidB, pnA} {
		ev := model.Event{Chat: grp, Sender: sender}
		if got := f.g.Projects(ctx, jid(t, ev.Chat)); len(got) == 0 {
			t.Fatalf("group message from %s denied", sender)
		}
	}
}

func TestGate_GroupMemberDMNotAllowed(t *testing.T) {
	// "other" is a member of the allowed group, but their DM is not listed.
	f := newFixture(t, defaultIndex())
	if got := f.g.Projects(context.Background(), jid(t, other)); len(got) != 0 {
		t.Fatalf("DM of group member allowed: %v", got)
	}
	if f.g.CanSend([]string{"p2"}, jid(t, other)) {
		t.Fatal("CanSend to group member DM = true")
	}
}

func TestGate_FromMeFollowsChat(t *testing.T) {
	f := newFixture(t, defaultIndex())
	ctx := context.Background()
	allowed := model.Event{Chat: pnA, Sender: "905000000001@s.whatsapp.net", FromMe: true}
	if got := f.g.Projects(ctx, jid(t, allowed.Chat)); len(got) == 0 {
		t.Fatal("fromMe message in allowed chat denied")
	}
	denied := model.Event{Chat: other, Sender: "905000000001@s.whatsapp.net", FromMe: true}
	if got := f.g.Projects(ctx, jid(t, denied.Chat)); len(got) != 0 {
		t.Fatal("fromMe message in unlisted chat allowed")
	}
}

func TestGate_ArchivedProjectDenied(t *testing.T) {
	// MembershipIndex excludes archived projects; after Reload the chat must be denied.
	f := newFixture(t, defaultIndex())
	ctx := context.Background()
	f.idx.set(map[string][]string{grp: {"p2"}}, nil) // p1 archived
	if err := f.g.Reload(ctx); err != nil {
		t.Fatal(err)
	}
	if got := f.g.Projects(ctx, jid(t, pnA)); len(got) != 0 {
		t.Fatalf("chat of archived project allowed: %v", got)
	}
	if f.g.CanSend([]string{"p1"}, jid(t, pnA)) {
		t.Fatal("CanSend into archived project = true")
	}
}

func TestGate_CanSendOnlyAgentProjects(t *testing.T) {
	f := newFixture(t, map[string][]string{pnA: {"p1"}, grp: {"p2", "p3"}})
	cases := []struct {
		agent []string
		chat  string
		want  bool
	}{
		{[]string{"p1"}, pnA, true},
		{[]string{"p2"}, pnA, false},
		{[]string{"p3"}, grp, true},
		{[]string{"p1"}, grp, false},
		{nil, pnA, false},
		{[]string{}, grp, false},
		{[]string{"p1", "p2"}, other, false},
	}
	for _, c := range cases {
		if got := f.g.CanSend(c.agent, jid(t, c.chat)); got != c.want {
			t.Errorf("CanSend(%v, %s) = %v, want %v", c.agent, c.chat, got, c.want)
		}
	}
}

func TestGate_DeniedBeforeReload(t *testing.T) {
	idx := &fakeIdx{m: defaultIndex()}
	g := New(idx.load, &fakeResolver{m: map[string]string{lidA: pnA}})
	ctx := context.Background()
	if got := g.Projects(ctx, jid(t, pnA)); len(got) != 0 {
		t.Fatalf("allowed before Reload: %v", got)
	}
	if g.CanSend([]string{"p1"}, jid(t, pnA)) {
		t.Fatal("CanSend before Reload = true")
	}
}

func TestGate_ReloadErrorFailsClosed(t *testing.T) {
	f := newFixture(t, defaultIndex())
	ctx := context.Background()
	boom := errors.New("db down")
	f.idx.set(nil, boom)
	if err := f.g.Reload(ctx); !errors.Is(err, boom) {
		t.Fatalf("Reload err = %v, want %v", err, boom)
	}
	if got := f.g.Projects(ctx, jid(t, pnA)); len(got) != 0 {
		t.Fatalf("allowed after failed reload: %v", got)
	}
	if f.g.CanSend([]string{"p1"}, jid(t, pnA)) {
		t.Fatal("CanSend after failed reload = true")
	}
	// A later successful reload restores access.
	f.idx.set(defaultIndex(), nil)
	if err := f.g.Reload(ctx); err != nil {
		t.Fatal(err)
	}
	if got := f.g.Projects(ctx, jid(t, pnA)); !reflect.DeepEqual(got, []string{"p1"}) {
		t.Fatalf("not restored: %v", got)
	}
}

func TestGate_BroadcastAndNewsletterDenied(t *testing.T) {
	// Even if such keys somehow landed in the index, they must never be allowed.
	f := newFixture(t, map[string][]string{
		"status@broadcast":              {"p1"},
		"123456@broadcast":              {"p1"},
		"120363000000000009@newsletter": {"p1"},
		pnA:                             {"p1"},
	})
	ctx := context.Background()
	for _, s := range []string{"status@broadcast", "123456@broadcast", "120363000000000009@newsletter"} {
		if got := f.g.Projects(ctx, jid(t, s)); len(got) != 0 {
			t.Errorf("Projects(%s) = %v, want empty", s, got)
		}
		if f.g.CanSend([]string{"p1"}, jid(t, s)) {
			t.Errorf("CanSend(%s) = true", s)
		}
	}
}

func TestGate_LIDResolvingToNonUserDenied(t *testing.T) {
	// A resolver returning a group/other server for a LID must not open that chat.
	f := newFixture(t, defaultIndex())
	f.res.put(lidB, grp)
	if got := f.g.Projects(context.Background(), jid(t, lidB)); len(got) != 0 {
		t.Fatalf("LID resolved to group allowed: %v", got)
	}
}

func TestGate_HoldCapDropsOldest(t *testing.T) {
	f := newFixture(t, map[string][]string{pnB: {"p1"}})
	lb := jid(t, lidB)
	for i := 0; i < HoldCap+5; i++ {
		f.g.Hold(model.Event{ID: fmt.Sprint(i), Chat: lidB, Sender: lidB}, lb)
	}
	if n := f.g.HeldCount(); n != HoldCap {
		t.Fatalf("HeldCount = %d, want %d", n, HoldCap)
	}
	f.res.put(lidB, pnB)
	out := f.g.Release(context.Background())
	if len(out) != HoldCap || out[0].ID != "5" || out[len(out)-1].ID != fmt.Sprint(HoldCap+4) {
		t.Fatalf("Release len=%d first=%s last=%s", len(out), out[0].ID, out[len(out)-1].ID)
	}
}

func TestGate_ProjectsReturnsCopy(t *testing.T) {
	f := newFixture(t, map[string][]string{pnA: {"p1", "p2"}})
	ctx := context.Background()
	got := f.g.Projects(ctx, jid(t, pnA))
	got[0] = "evil"
	_ = append(got[:1], "evil2")
	if again := f.g.Projects(ctx, jid(t, pnA)); !reflect.DeepEqual(again, []string{"p1", "p2"}) {
		t.Fatalf("cache mutated via returned slice: %v", again)
	}
}

func TestGate_DeviceSuffixNormalized(t *testing.T) {
	f := newFixture(t, map[string][]string{pnA: {"p1"}, "905559876543:7@s.whatsapp.net": {"p9"}})
	ctx := context.Background()
	if got := f.g.Projects(ctx, jid(t, "905321234567:12@s.whatsapp.net")); !reflect.DeepEqual(got, []string{"p1"}) {
		t.Fatalf("device JID not normalized: %v", got)
	}
	c, ok := f.g.Canonical(ctx, jid(t, "905321234567:12@s.whatsapp.net"))
	if !ok || c.String() != pnA {
		t.Fatalf("Canonical = %v,%v", c, ok)
	}
	// Device LID resolves too.
	if got := f.g.Projects(ctx, jid(t, "123456789012345:3@lid")); !reflect.DeepEqual(got, []string{"p1"}) {
		t.Fatalf("device LID not normalized: %v", got)
	}
	// Index keys with device suffix are normalized on load.
	if got := f.g.Projects(ctx, jid(t, pnB)); !reflect.DeepEqual(got, []string{"p9"}) {
		t.Fatalf("index key not normalized: %v", got)
	}
}

func TestGate_ResolverErrorDenied(t *testing.T) {
	idx := &fakeIdx{m: defaultIndex()}
	g := New(idx.load, errResolver{})
	if err := g.Reload(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := g.Projects(context.Background(), jid(t, lidA)); len(got) != 0 {
		t.Fatalf("allowed despite resolver error: %v", got)
	}
}

type errResolver struct{}

func (errResolver) PNForLID(context.Context, types.JID) (types.JID, error) {
	return types.JID{}, errors.New("io")
}

func TestGate_NilResolver(t *testing.T) {
	idx := &fakeIdx{m: defaultIndex()}
	g := New(idx.load, nil)
	if err := g.Reload(context.Background()); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if got := g.Projects(ctx, jid(t, lidA)); len(got) != 0 {
		t.Fatalf("LID allowed with nil resolver: %v", got)
	}
	if got := g.Projects(ctx, jid(t, pnA)); len(got) != 1 {
		t.Fatalf("PN denied with nil resolver: %v", got)
	}
}

func TestGate_Concurrent(t *testing.T) {
	f := newFixture(t, map[string][]string{pnA: {"p1"}, pnB: {"p1"}})
	ctx := context.Background()
	lb := jid(t, lidB)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			for j := 0; j < 200; j++ {
				switch j % 5 {
				case 0:
					_ = f.g.Reload(ctx)
				case 1:
					f.g.Projects(ctx, jid(t, lidA))
				case 2:
					f.g.CanSend([]string{"p1"}, jid(t, pnA))
				case 3:
					f.g.Hold(model.Event{ID: fmt.Sprint(i, "-", j), Chat: lidB}, lb)
				case 4:
					f.g.Release(ctx)
				}
			}
		}(i)
	}
	wg.Add(1)
	go func() { defer wg.Done(); f.res.put(lidB, pnB) }()
	wg.Wait()
	f.g.Release(ctx)
	if n := f.g.HeldCount(); n != 0 {
		t.Fatalf("HeldCount = %d after final release", n)
	}
}

func TestGate_HoldGroupEventWithSenderLIDNotReleased(t *testing.T) {
	// Group is NOT allowed; sender LID resolves to an allowed DM contact. Must never leak.
	f := newFixture(t, map[string][]string{pnA: {"p1"}})
	ctx := context.Background()
	f.g.Hold(model.Event{ID: "g1", Chat: grp, Sender: lidA}, jid(t, lidA))
	if n := f.g.HeldCount(); n != 0 {
		t.Fatalf("HeldCount = %d, want 0 (group event must not be held by sender LID)", n)
	}
	if out := f.g.Release(ctx); len(out) != 0 {
		t.Fatalf("group event leaked via sender LID: %+v", out)
	}
}

func TestGate_HoldMismatchedLIDRejected(t *testing.T) {
	f := newFixture(t, map[string][]string{pnA: {"p1"}, pnB: {"p1"}})
	ctx := context.Background()
	// Chat is lidB, but held under lidA.
	f.g.Hold(model.Event{ID: "x1", Chat: lidB, Sender: lidB}, jid(t, lidA))
	// Held under a non-LID JID.
	f.g.Hold(model.Event{ID: "x2", Chat: pnA, Sender: pnA}, jid(t, pnA))
	// Unparseable chat.
	f.g.Hold(model.Event{ID: "x3", Chat: "garbage", Sender: lidA}, jid(t, lidA))
	if n := f.g.HeldCount(); n != 0 {
		t.Fatalf("HeldCount = %d, want 0", n)
	}
	f.res.put(lidB, pnB)
	if out := f.g.Release(ctx); len(out) != 0 {
		t.Fatalf("mismatched hold released: %+v", out)
	}
	// Device-suffixed chat LID matching the held LID is accepted.
	f.g.Hold(model.Event{ID: "ok", Chat: "123456789012345:4@lid", Sender: lidA}, jid(t, lidA))
	out := f.g.Release(ctx)
	if len(out) != 1 || out[0].Chat != pnA || out[0].Sender != pnA {
		t.Fatalf("Release = %+v, want ok rewritten to PN", out)
	}
}

func TestGate_ResolvedAfterTTLStillDropped(t *testing.T) {
	f := newFixture(t, map[string][]string{pnB: {"p1"}})
	ctx := context.Background()
	f.g.Hold(model.Event{ID: "m1", Chat: lidB, Sender: lidB}, jid(t, lidB))
	f.clk.add(30 * time.Minute)
	f.res.put(lidB, pnB)
	if out := f.g.Release(ctx); len(out) != 0 {
		t.Fatalf("expired event released after resolve: %+v", out)
	}
	if n := f.g.HeldCount(); n != 0 {
		t.Fatalf("HeldCount = %d, want 0", n)
	}
}

func TestGate_HoldPrunesExpired(t *testing.T) {
	f := newFixture(t, map[string][]string{pnB: {"p1"}})
	lb := jid(t, lidB)
	f.g.Hold(model.Event{ID: "old", Chat: lidB}, lb)
	f.clk.add(HoldTTL)
	f.g.Hold(model.Event{ID: "new", Chat: lidB}, lb)
	if n := f.g.HeldCount(); n != 1 {
		t.Fatalf("HeldCount = %d, want 1 (expired pruned on Hold)", n)
	}
}

func TestGate_ReleaseRewritesQuotedSender(t *testing.T) {
	f := newFixture(t, map[string][]string{pnB: {"p1"}})
	f.g.Hold(model.Event{ID: "q", Chat: lidB, Sender: lidB, Quoted: &model.Quoted{ID: "z", Sender: lidB}}, jid(t, lidB))
	f.res.put(lidB, pnB)
	out := f.g.Release(context.Background())
	if len(out) != 1 || out[0].Quoted == nil || out[0].Quoted.Sender != pnB {
		t.Fatalf("Quoted.Sender not rewritten: %+v", out)
	}
}
