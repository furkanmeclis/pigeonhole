package wa

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waHistorySync"
	"go.mau.fi/whatsmeow/proto/waWeb"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"

	"github.com/furkanmeclis/pigeonhole/sidecar/internal/gate"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/model"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/monitor"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/store"
)

// Compile-time: the real implementations satisfy the pipeline's interfaces.
var (
	_ Gate      = (*gate.Gate)(nil)
	_ Saver     = (*store.DB)(nil)
	_ Publisher = (*monitor.Hub)(nil)
)

const (
	allowedPN = "905551112233@s.whatsapp.net"
	deniedPN  = "905550000000@s.whatsapp.net"
	knownLID  = "111222333@lid"
	unkLID    = "999888777@lid"
)

type fakeGate struct {
	mu       sync.Mutex
	lids     map[string]string   // lid -> pn
	projects map[string][]string // canonical -> project ids
	held     []model.Event
	release  []model.Event
}

func newFakeGate() *fakeGate {
	return &fakeGate{
		lids:     map[string]string{knownLID: allowedPN},
		projects: map[string][]string{allowedPN: {"p1"}},
	}
}

func (g *fakeGate) Canonical(_ context.Context, j types.JID) (types.JID, bool) {
	j = j.ToNonAD()
	if j.Server != types.HiddenUserServer {
		return j, true
	}
	pn, ok := g.lids[j.String()]
	if !ok {
		return types.JID{}, false
	}
	out, err := types.ParseJID(pn)
	return out, err == nil
}

func (g *fakeGate) Projects(ctx context.Context, j types.JID) []string {
	c, ok := g.Canonical(ctx, j)
	if !ok {
		return nil
	}
	return g.projects[c.String()]
}

func (g *fakeGate) Hold(ev model.Event, lid types.JID) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if ev.Chat == lid.ToNonAD().String() {
		g.held = append(g.held, ev)
	}
}

func (g *fakeGate) Release(context.Context) []model.Event {
	g.mu.Lock()
	defer g.mu.Unlock()
	r := g.release
	g.release = nil
	return r
}

type fakeStore struct {
	saved []model.Event
	err   error
}

func (s *fakeStore) SaveMessage(_ context.Context, ev model.Event) error {
	if s.err != nil {
		return s.err
	}
	s.saved = append(s.saved, ev)
	return nil
}

type pub struct {
	ev       model.Event
	projects []string
}

type fakeHub struct{ pubs []pub }

func (h *fakeHub) Publish(ev model.Event, ps []string) { h.pubs = append(h.pubs, pub{ev, ps}) }

func newPipe() (*Pipeline, *fakeGate, *fakeStore, *fakeHub) {
	g, s, h := newFakeGate(), &fakeStore{}, &fakeHub{}
	return &Pipeline{Gate: g, Store: s, Hub: h, Log: zerolog.Nop()}, g, s, h
}

func jid(s string) types.JID {
	j, err := types.ParseJID(s)
	if err != nil {
		panic(err)
	}
	return j
}

func evIn(chat, sender, text string) model.Event {
	return model.Event{ID: "M1", Chat: chat, Sender: sender, TS: time.Unix(1700000000, 0), Type: "text", Text: text}
}

func TestPipeline_AllowedSavedAndPublished(t *testing.T) {
	p, _, s, h := newPipe()
	p.Ingest(ctx(), evIn(allowedPN, allowedPN, "selam"), jid(allowedPN))
	if len(s.saved) != 1 || s.saved[0].Text != "selam" || s.saved[0].Chat != allowedPN {
		t.Fatalf("saved %+v", s.saved)
	}
	if len(h.pubs) != 1 || h.pubs[0].ev.ID != "M1" || len(h.pubs[0].projects) != 1 || h.pubs[0].projects[0] != "p1" {
		t.Fatalf("pubs %+v", h.pubs)
	}
}

func TestPipeline_DeniedNeverSaved(t *testing.T) {
	p, g, s, h := newPipe()
	p.Ingest(ctx(), evIn(deniedPN, deniedPN, "gizli"), jid(deniedPN))
	// group not in allow-list, device-suffixed raw chat
	p.Ingest(ctx(), evIn("120363000@g.us", deniedPN, "gizli"), jid("120363000@g.us"))
	if len(s.saved) != 0 || len(h.pubs) != 0 || len(g.held) != 0 {
		t.Fatalf("denied leaked: saved=%v pubs=%v held=%v", s.saved, h.pubs, g.held)
	}
}

func TestPipeline_ChatMismatchDropped(t *testing.T) {
	p, _, s, h := newPipe()
	// event claims a denied chat but rawChat is allowed: must never be stored under the allowed chat
	p.Ingest(ctx(), evIn(deniedPN, deniedPN, "gizli"), jid(allowedPN))
	if len(s.saved) != 0 || len(h.pubs) != 0 {
		t.Fatalf("mismatch leaked: saved=%v pubs=%v", s.saved, h.pubs)
	}
	if p.Dropped() != 1 {
		t.Fatalf("dropped=%d", p.Dropped())
	}
}

func TestPipeline_UnknownLIDHeld(t *testing.T) {
	p, g, s, h := newPipe()
	p.Ingest(ctx(), evIn(unkLID, unkLID, "kim"), jid(unkLID))
	if len(g.held) != 1 || g.held[0].Chat != unkLID {
		t.Fatalf("held %+v", g.held)
	}
	if len(s.saved) != 0 || len(h.pubs) != 0 {
		t.Fatalf("unknown LID must not be saved/published: %v %v", s.saved, h.pubs)
	}
}

func TestPipeline_LIDCanonicalizedBeforeSave(t *testing.T) {
	p, _, s, h := newPipe()
	ev := evIn(knownLID, knownLID, "selam")
	ev.Quoted = &model.Quoted{ID: "Q", Sender: knownLID}
	p.Ingest(ctx(), ev, jid("111222333:4@lid"))
	if len(s.saved) != 1 {
		t.Fatalf("saved %+v", s.saved)
	}
	got := s.saved[0]
	if got.Chat != allowedPN || got.Sender != allowedPN || got.Quoted.Sender != allowedPN {
		t.Fatalf("not canonicalized: %+v quoted=%+v", got, got.Quoted)
	}
	if ev.Quoted.Sender != knownLID {
		t.Fatal("caller's Quoted mutated")
	}
	if len(h.pubs) != 1 || h.pubs[0].ev.Chat != allowedPN {
		t.Fatalf("pubs %+v", h.pubs)
	}
}

func TestPipeline_SenderLIDUnknownKept(t *testing.T) {
	p, _, s, _ := newPipe()
	p.Ingest(ctx(), evIn(allowedPN, unkLID, "x"), jid(allowedPN))
	if len(s.saved) != 1 || s.saved[0].Sender != unkLID {
		t.Fatalf("saved %+v", s.saved)
	}
}

func TestPipeline_SaveErrorNotPublished(t *testing.T) {
	p, _, s, h := newPipe()
	s.err = errors.New("disk full")
	p.Ingest(ctx(), evIn(allowedPN, allowedPN, "selam"), jid(allowedPN))
	if len(h.pubs) != 0 {
		t.Fatalf("published despite save error: %+v", h.pubs)
	}
}

func TestPipeline_DroppedCounter(t *testing.T) {
	p, _, _, _ := newPipe()
	if p.Dropped() != 0 {
		t.Fatal("initial")
	}
	p.Ingest(ctx(), evIn(deniedPN, deniedPN, "a"), jid(deniedPN))
	p.Ingest(ctx(), evIn(deniedPN, deniedPN, "b"), jid(deniedPN))
	p.Ingest(ctx(), evIn(allowedPN, allowedPN, "c"), jid(allowedPN))
	p.Ingest(ctx(), evIn(unkLID, unkLID, "d"), jid(unkLID)) // held, not dropped
	if p.Dropped() != 2 {
		t.Fatalf("dropped=%d", p.Dropped())
	}
}

func TestPipeline_ReleaseHeldSavesAndPublishes(t *testing.T) {
	p, g, s, h := newPipe()
	g.release = []model.Event{evIn(allowedPN, allowedPN, "late"), evIn(deniedPN, deniedPN, "nope")}
	p.ReleaseHeld(ctx())
	if len(s.saved) != 1 || s.saved[0].Text != "late" {
		t.Fatalf("saved %+v", s.saved)
	}
	if len(h.pubs) != 1 || h.pubs[0].ev.Text != "late" {
		t.Fatalf("pubs %+v", h.pubs)
	}
}

func TestPipeline_NamerOnlyForAllowed(t *testing.T) {
	p, _, s, _ := newPipe()
	var asked []string
	p.Namer = func(_ context.Context, j types.JID) string {
		asked = append(asked, j.String())
		return "Ali"
	}
	p.Ingest(ctx(), evIn(deniedPN, deniedPN, "a"), jid(deniedPN))
	p.Ingest(ctx(), evIn(unkLID, unkLID, "b"), jid(unkLID))
	p.Ingest(ctx(), evIn(knownLID, knownLID, "c"), jid(knownLID))
	if len(asked) != 1 || asked[0] != allowedPN {
		t.Fatalf("namer asked for %v", asked)
	}
	if len(s.saved) != 1 || s.saved[0].ChatName != "Ali" {
		t.Fatalf("saved %+v", s.saved)
	}
}

func webMsg(id, text string) *waHistorySync.HistorySyncMsg {
	return &waHistorySync.HistorySyncMsg{Message: &waWeb.WebMessageInfo{
		Key:              &waCommon.MessageKey{ID: proto.String(id)},
		Message:          &waE2E.Message{Conversation: proto.String(text)},
		MessageTimestamp: proto.Uint64(1700000000),
	}}
}

// parseFake mimics whatsmeow's Client.ParseWebMessage for 1:1 chats.
func parseFake(calls *[]string) ParseFunc {
	return func(chat types.JID, wm *waWeb.WebMessageInfo) (*events.Message, error) {
		*calls = append(*calls, chat.String())
		return &events.Message{
			Info: types.MessageInfo{
				MessageSource: types.MessageSource{Chat: chat, Sender: chat},
				ID:            wm.GetKey().GetID(),
				Timestamp:     time.Unix(int64(wm.GetMessageTimestamp()), 0),
			},
			RawMessage: wm.GetMessage(),
		}, nil
	}
}

func TestPipeline_HistorySyncFiltered(t *testing.T) {
	p, g, s, h := newPipe()
	hs := &waHistorySync.HistorySync{Conversations: []*waHistorySync.Conversation{
		{ID: proto.String(allowedPN), Messages: []*waHistorySync.HistorySyncMsg{webMsg("A1", "bir"), webMsg("A2", "iki")}},
		{ID: proto.String(deniedPN), Messages: []*waHistorySync.HistorySyncMsg{webMsg("D1", "gizli")}},
		{ID: proto.String("120363000@g.us"), Messages: []*waHistorySync.HistorySyncMsg{webMsg("G1", "gizli")}},
		{ID: proto.String(unkLID), Messages: []*waHistorySync.HistorySyncMsg{webMsg("L1", "bekle")}},
		{ID: proto.String("not a jid@@"), Messages: []*waHistorySync.HistorySyncMsg{webMsg("X1", "x")}},
	}}
	var calls []string
	p.IngestHistory(ctx(), hs, parseFake(&calls))
	for _, c := range calls {
		if c == deniedPN || c == "120363000@g.us" {
			t.Fatalf("denied conversation parsed: %v", calls)
		}
	}
	if len(s.saved) != 2 || s.saved[0].ID != "A1" || s.saved[1].ID != "A2" {
		t.Fatalf("saved %+v", s.saved)
	}
	for _, e := range s.saved {
		if e.Text == "gizli" {
			t.Fatal("denied text saved")
		}
	}
	if len(h.pubs) != 2 {
		t.Fatalf("pubs %+v", h.pubs)
	}
	if len(g.held) != 1 || g.held[0].ID != "L1" {
		t.Fatalf("unknown-LID conversation must be held: %+v", g.held)
	}
}

func ctx() context.Context { return context.Background() }

type fakeLIDMap struct{ log *[]string }

func (f fakeLIDMap) PutLIDMapping(_ context.Context, lid, pn string) error {
	*f.log = append(*f.log, "map "+lid+"="+pn)
	return nil
}

func TestPipeline_HistoryLIDMappingsStoredFirst(t *testing.T) {
	p, _, _, _ := newPipe()
	var order []string
	p.LIDMap = fakeLIDMap{&order}
	hs := &waHistorySync.HistorySync{
		PhoneNumberToLidMappings: []*waHistorySync.PhoneNumberToLIDMapping{
			{PnJID: proto.String("905557776655@s.whatsapp.net"), LidJID: proto.String("444555666:3@lid")},
			{PnJID: proto.String("120363000@g.us"), LidJID: proto.String("1@lid")},               // not a PN: ignored
			{PnJID: proto.String("905557776655@s.whatsapp.net"), LidJID: proto.String("x@g.us")}, // not a LID: ignored
		},
		Conversations: []*waHistorySync.Conversation{
			{ID: proto.String(allowedPN), Messages: []*waHistorySync.HistorySyncMsg{webMsg("A1", "bir")}},
		},
	}
	p.IngestHistory(ctx(), hs, parseFake(&order))
	want := []string{"map 444555666@lid=905557776655@s.whatsapp.net", allowedPN}
	if len(order) != 2 || order[0] != want[0] || order[1] != want[1] {
		t.Fatalf("order %v want %v", order, want)
	}
}

func TestPipeline_IgnoredMutationNotPublished(t *testing.T) {
	p, _, s, h := newPipe()
	s.err = fmt.Errorf("wrapped: %w", store.ErrIgnored)
	ev := evIn(allowedPN, allowedPN, "x")
	ev.Type, ev.Edited = "edit", true
	p.Ingest(ctx(), ev, jid(allowedPN))
	if len(h.pubs) != 0 {
		t.Fatalf("ignored mutation published: %+v", h.pubs)
	}
}
