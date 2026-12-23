package wa

import (
	"context"
	"testing"

	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waHistorySync"
	"google.golang.org/protobuf/proto"

	"github.com/furkanmeclis/pigeonhole/sidecar/internal/model"
)

type acceptCall struct {
	ev       model.Event
	projects []string
	live     bool
}

type fakeExt struct {
	calls       []acceptCall
	proc        *model.Processing
	started     int
	hub         *fakeHub
	pubsAtStart int
}

func (f *fakeExt) Accept(_ context.Context, ev model.Event, projects []string, live bool) (*model.Processing, func()) {
	f.calls = append(f.calls, acceptCall{ev, projects, live})
	if f.proc == nil {
		return nil, nil
	}
	return f.proc, func() { f.started++; f.pubsAtStart = len(f.hub.pubs) }
}

func TestPipeline_ExtNilIsUnchanged(t *testing.T) {
	p, _, s, h := newPipe()
	p.Ingest(ctx(), evIn(allowedPN, allowedPN, "selam"), jid(allowedPN))
	if len(h.pubs) != 1 || h.pubs[0].ev.Processing != nil || s.saved[0].Processing != nil {
		t.Fatalf("pubs %+v", h.pubs)
	}
}

func TestPipeline_ProcessingOnlyOnPublishedCopy(t *testing.T) {
	p, _, s, h := newPipe()
	f := &fakeExt{proc: &model.Processing{Status: "pending", Kind: "transcript", Note: "n"}, hub: h}
	p.Ext = f
	p.Ingest(ctx(), evIn(allowedPN, allowedPN, "selam"), jid(allowedPN))
	if len(f.calls) != 1 || !f.calls[0].live || len(f.calls[0].projects) != 1 || f.calls[0].projects[0] != "p1" || f.calls[0].ev.Chat != allowedPN {
		t.Fatalf("calls %+v", f.calls)
	}
	if len(h.pubs) != 1 || h.pubs[0].ev.Processing == nil || h.pubs[0].ev.Processing.Note != "n" {
		t.Fatalf("pubs %+v", h.pubs)
	}
	if len(s.saved) != 1 || s.saved[0].Processing != nil {
		t.Fatalf("saved %+v", s.saved)
	}
	if f.started != 1 || f.pubsAtStart != 1 {
		t.Fatalf("start must run once, after Publish: started=%d pubsAtStart=%d", f.started, f.pubsAtStart)
	}
	// released held events are live too
	f.calls = nil
	p.Ext = f
	g := p.Gate.(*fakeGate)
	g.release = []model.Event{evIn(allowedPN, allowedPN, "late")}
	p.ReleaseHeld(ctx())
	if len(f.calls) != 1 || !f.calls[0].live {
		t.Fatalf("release calls %+v", f.calls)
	}
}

func TestPipeline_ExtNotCalledOnSaveError(t *testing.T) {
	p, _, s, h := newPipe()
	f := &fakeExt{hub: h}
	p.Ext = f
	s.err = context.Canceled
	p.Ingest(ctx(), evIn(allowedPN, allowedPN, "selam"), jid(allowedPN))
	if len(f.calls) != 0 {
		t.Fatalf("calls %+v", f.calls)
	}
}

func TestPipeline_HistoryNotLive(t *testing.T) {
	p, _, _, h := newPipe()
	f := &fakeExt{hub: h}
	p.Ext = f
	hs := &waHistorySync.HistorySync{Conversations: []*waHistorySync.Conversation{
		{ID: proto.String(allowedPN), Messages: []*waHistorySync.HistorySyncMsg{webMsg("A1", "bir")}},
	}}
	var calls []string
	p.IngestHistory(ctx(), hs, parseFake(&calls))
	if len(f.calls) != 1 || f.calls[0].live {
		t.Fatalf("calls %+v", f.calls)
	}
}

func TestPipeline_DroppedChatNeverReachesExt(t *testing.T) {
	p, _, _, h := newPipe()
	f := &fakeExt{hub: h}
	p.Ext = f
	p.Ingest(ctx(), evIn(deniedPN, deniedPN, "gizli"), jid(deniedPN))
	p.Ingest(ctx(), evIn(unkLID, unkLID, "kim"), jid(unkLID))
	p.Ingest(ctx(), evIn(deniedPN, deniedPN, "gizli"), jid(allowedPN))
	if len(f.calls) != 0 {
		t.Fatalf("calls %+v", f.calls)
	}
}

func TestMediaSeconds(t *testing.T) {
	raw, _ := proto.Marshal(&waE2E.AudioMessage{Seconds: proto.Uint32(42), PTT: proto.Bool(true)})
	if n, ok := MediaSeconds("voice", raw); !ok || n != 42 {
		t.Fatalf("voice %d %v", n, ok)
	}
	raw, _ = proto.Marshal(&waE2E.VideoMessage{Seconds: proto.Uint32(7)})
	if n, ok := MediaSeconds("video", raw); !ok || n != 7 {
		t.Fatalf("video %d %v", n, ok)
	}
	raw, _ = proto.Marshal(&waE2E.AudioMessage{})
	if _, ok := MediaSeconds("audio", raw); ok {
		t.Fatal("unknown duration must be !ok")
	}
	if _, ok := MediaSeconds("image", raw); ok {
		t.Fatal("image")
	}
	if _, ok := MediaSeconds("audio", nil); ok {
		t.Fatal("no raw")
	}
}

type histHub struct {
	fakeHub
	hist []pub
}

func (h *histHub) PublishHistory(ev model.Event, ps []string) { h.hist = append(h.hist, pub{ev, ps}) }

func TestPipeline_HistoryUsesHistoryPublisherAndCounts(t *testing.T) {
	p, _, _, _ := newPipe()
	h := &histHub{}
	p.Hub = h
	hs := &waHistorySync.HistorySync{Conversations: []*waHistorySync.Conversation{
		{ID: proto.String(allowedPN), Messages: []*waHistorySync.HistorySyncMsg{webMsg("A1", "bir"), webMsg("A2", "iki")}},
		{ID: proto.String(deniedPN), Messages: []*waHistorySync.HistorySyncMsg{webMsg("D1", "gizli")}},
	}}
	var calls []string
	n := p.IngestHistory(ctx(), hs, parseFake(&calls))
	if len(h.hist) != 2 || len(h.pubs) != 0 {
		t.Fatalf("history pubs %d, live pubs %d", len(h.hist), len(h.pubs))
	}
	if len(n) != 1 || n[allowedPN] != 2 {
		t.Fatalf("counts %v", n)
	}
	p.Ingest(ctx(), evIn(allowedPN, allowedPN, "canlı"), jid(allowedPN))
	if len(h.pubs) != 1 {
		t.Fatal("live messages use Publish")
	}
}

var _ = waE2E.Message{}

func timedMsg(id string, sec uint64) *waHistorySync.HistorySyncMsg {
	m := webMsg(id, id)
	m.Message.MessageTimestamp = proto.Uint64(sec)
	return m
}

func syncOf(typ waHistorySync.HistorySync_HistorySyncType, msgs ...*waHistorySync.HistorySyncMsg) *waHistorySync.HistorySync {
	return &waHistorySync.HistorySync{SyncType: typ.Enum(), Conversations: []*waHistorySync.Conversation{{ID: proto.String(allowedPN), Messages: msgs}}}
}

func TestPipeline_HistoryOldestFirst(t *testing.T) {
	for name, msgs := range map[string][]*waHistorySync.HistorySyncMsg{
		"newest first": {timedMsg("D", 30), timedMsg("C", 20), timedMsg("B", 20), timedMsg("A", 10)},
		"oldest first": {timedMsg("A", 10), timedMsg("B", 20), timedMsg("C", 20), timedMsg("D", 30)},
	} {
		var calls []string
		p, _, _, _ := newPipe()
		h := &histHub{}
		p.Hub = h
		p.IngestHistory(ctx(), syncOf(waHistorySync.HistorySync_RECENT, msgs...), parseFake(&calls))
		got := ""
		for _, x := range h.hist {
			got += x.ev.ID
			if x.ev.Backfill {
				t.Fatalf("%s: %s marked as backfill", name, x.ev.ID)
			}
		}
		if got != "ABCD" {
			t.Fatalf("%s: published %s", name, got)
		}
	}
}

// The answer to fetch_history is stored, counted and marked, but monitors only get history_filled.
func TestPipeline_OnDemandStoredNotPublished(t *testing.T) {
	var calls []string
	p, _, s, _ := newPipe()
	h := &histHub{}
	p.Hub = h
	n := p.IngestHistory(ctx(), syncOf(waHistorySync.HistorySync_ON_DEMAND, timedMsg("B", 20), timedMsg("A", 10)), parseFake(&calls))
	if n[allowedPN] != 2 || len(h.hist) != 0 || len(h.pubs) != 0 {
		t.Fatalf("counts %v, published %d+%d", n, len(h.hist), len(h.pubs))
	}
	if len(s.saved) != 2 || s.saved[0].ID != "A" || s.saved[1].ID != "B" || !s.saved[0].Backfill || !s.saved[1].Backfill {
		t.Fatalf("saved %+v", s.saved)
	}
}
