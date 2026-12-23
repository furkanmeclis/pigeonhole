package wa

import (
	"context"
	"errors"
	"slices"
	"sync/atomic"

	"github.com/rs/zerolog"
	"go.mau.fi/whatsmeow/proto/waHistorySync"
	"go.mau.fi/whatsmeow/proto/waWeb"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"

	"github.com/furkanmeclis/pigeonhole/sidecar/internal/model"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/store"
)

// Gate is the subset of *gate.Gate the pipeline needs.
type Gate interface {
	Canonical(ctx context.Context, jid types.JID) (types.JID, bool)
	Projects(ctx context.Context, chat types.JID) []string
	Hold(ev model.Event, lid types.JID)
	Release(ctx context.Context) []model.Event
}

// Saver persists events (*store.DB).
type Saver interface {
	SaveMessage(ctx context.Context, ev model.Event) error
}

// Publisher fans events out to monitors (*monitor.Hub, or *alerts.Alerter in front of it).
type Publisher interface {
	Publish(ev model.Event, projectIDs []string)
}

// HistoryPublisher is implemented by publishers that treat history-sync messages differently
// from live ones (*alerts.Alerter: no notification for old messages).
type HistoryPublisher interface {
	PublishHistory(ev model.Event, projectIDs []string)
}

// LIDWriter records LID -> phone-number mappings (*store.DB).
type LIDWriter interface {
	PutLIDMapping(ctx context.Context, lid, pn string) error
}

// Enricher is an extension hook that runs after a message was saved (*transcribe.Manager).
// Accept may return a processing note for the published copy (never saved) and a start
// function, called once after Publish. live is false for history-sync messages.
type Enricher interface {
	Accept(ctx context.Context, ev model.Event, projects []string, live bool) (proc *model.Processing, start func())
}

// ParseFunc turns a history-sync web message into a message event; in production it is
// (*whatsmeow.Client).ParseWebMessage.
type ParseFunc func(chat types.JID, msg *waWeb.WebMessageInfo) (*events.Message, error)

// Pipeline is the single path by which WhatsApp events reach storage and monitors.
//
// Order: Canonical -> (unknown LID: Hold) -> Projects -> (none: drop) -> SaveMessage -> Publish.
// Nothing from a chat without an active project is ever saved, published or logged with
// content. Use a *Pipeline (it holds an atomic counter). Safe for concurrent use if its
// dependencies are.
type Pipeline struct {
	Gate  Gate
	Store Saver
	Hub   Publisher
	Log   zerolog.Logger
	// Namer, if set, fills ChatName. It is called only for allowed (canonical) chats.
	Namer func(ctx context.Context, chat types.JID) string
	// LIDMap, if set, receives the LID mappings carried by history syncs.
	LIDMap LIDWriter
	// Ext, if set, sees every saved message of an allowed chat (nil = no extensions).
	Ext Enricher

	dropped atomic.Uint64
}

// Dropped returns how many events were discarded because their chat is not allowed
// (or was inconsistent). Held events are not counted.
func (p *Pipeline) Dropped() uint64 { return p.dropped.Load() }

func (p *Pipeline) drop(n int, reason string) {
	total := p.dropped.Add(uint64(n))
	// Never log chat ids, senders or content of dropped events.
	p.Log.Debug().Str("reason", reason).Int("n", n).Uint64("dropped_total", total).Msg("event dropped")
}

// Ingest routes one event whose chat is rawChat (as received; may be a LID or carry a
// device suffix). ev.Chat must equal rawChat without device suffix, otherwise the event is
// dropped (fail closed: an event is never re-homed into another chat).
func (p *Pipeline) Ingest(ctx context.Context, ev model.Event, rawChat types.JID) {
	p.ingest(ctx, ev, rawChat, true)
}

// ingest returns the canonical chat when the event was saved ("" otherwise).
func (p *Pipeline) ingest(ctx context.Context, ev model.Event, rawChat types.JID, live bool) string {
	raw := rawChat.ToNonAD()
	if raw.User == "" || ev.Chat != raw.String() {
		p.drop(1, "chat_mismatch")
		return ""
	}
	canonical, ok := p.Gate.Canonical(ctx, raw)
	if !ok {
		if raw.Server == types.HiddenUserServer {
			p.Gate.Hold(ev, raw) // memory only; re-ingested by ReleaseHeld once resolved
			return ""
		}
		p.drop(1, "unresolvable")
		return ""
	}
	projects := p.Gate.Projects(ctx, canonical)
	if len(projects) == 0 {
		p.drop(1, "not_allowed")
		return ""
	}

	ev.Chat = canonical.String()
	ev.Sender = p.cosmeticPN(ctx, ev.Sender)
	if ev.Quoted != nil && ev.Quoted.Sender != "" {
		q := *ev.Quoted // never mutate the caller's struct
		q.Sender = p.cosmeticPN(ctx, q.Sender)
		ev.Quoted = &q
	}
	if p.Namer != nil && ev.ChatName == "" {
		ev.ChatName = p.Namer(ctx, canonical)
	}

	if err := p.Store.SaveMessage(ctx, ev); err != nil {
		if errors.Is(err, store.ErrIgnored) {
			// Edit/revoke by someone other than the sender, or an id reused by another
			// sender: not applied and not published. No ids or content in the log.
			p.Log.Debug().Str("type", ev.Type).Msg("message mutation ignored: sender mismatch")
			return ""
		}
		p.Log.Error().Err(err).Str("type", ev.Type).Msg("save message failed; not published")
		return ""
	}
	var start func()
	if p.Ext != nil {
		ev.Processing, start = p.Ext.Accept(ctx, ev, projects, live)
	}
	if ev.Backfill {
		// The agent asked for these: it gets history_filled and reads them with get_history.
	} else if hp, ok := p.Hub.(HistoryPublisher); ok && !live {
		hp.PublishHistory(ev, projects)
	} else {
		p.Hub.Publish(ev, projects)
	}
	if start != nil {
		start()
	}
	return ev.Chat
}

// cosmeticPN rewrites a LID sender to its phone-number JID when known; otherwise unchanged.
func (p *Pipeline) cosmeticPN(ctx context.Context, s string) string {
	j, err := types.ParseJID(s)
	if err != nil || j.Server != types.HiddenUserServer {
		return s
	}
	if pn, ok := p.Gate.Canonical(ctx, j); ok {
		return pn.String()
	}
	return s
}

// ReleaseHeld re-ingests held events whose LID has since been resolved.
func (p *Pipeline) ReleaseHeld(ctx context.Context) {
	for _, ev := range p.Gate.Release(ctx) {
		chat, err := types.ParseJID(ev.Chat)
		if err != nil {
			p.drop(1, "bad_chat")
			continue
		}
		p.Ingest(ctx, ev, chat)
	}
}

// IngestHistory filters a history-sync blob per conversation before parsing any message:
// a conversation whose chat is not allowed (and is not an unresolved LID, which is held)
// is skipped whole. Allowed messages go through parse -> Normalize -> Ingest.
//
// LID -> PN mappings in the blob are stored first (if LIDMap is set) so LID conversations
// in the same blob can be resolved. Phones send a conversation newest or oldest first; it is
// stored and published oldest first. The answer to a request (ON_DEMAND, fetch_history) is
// stored as Backfill and not published. It returns how many messages were saved per canonical chat.
func (p *Pipeline) IngestHistory(ctx context.Context, hs *waHistorySync.HistorySync, parse ParseFunc) map[string]int {
	saved := map[string]int{}
	p.storeHistoryLIDs(ctx, hs)
	backfill := hs.GetSyncType() == waHistorySync.HistorySync_ON_DEMAND
	for _, conv := range hs.GetConversations() {
		msgs := conv.GetMessages()
		chat, err := types.ParseJID(conv.GetID())
		if err != nil || chat.User == "" {
			p.drop(len(msgs), "history_bad_chat")
			continue
		}
		chat = chat.ToNonAD()
		if c, ok := p.Gate.Canonical(ctx, chat); ok {
			if len(p.Gate.Projects(ctx, c)) == 0 {
				p.drop(len(msgs), "history_not_allowed")
				continue
			}
			saved[c.String()] += 0 // an allowed chat is reported even when nothing was stored
		} else if chat.Server != types.HiddenUserServer {
			p.drop(len(msgs), "history_unresolvable")
			continue
		}
		var evs []histEvent
		for _, hm := range msgs {
			wm := hm.GetMessage()
			if wm == nil {
				continue
			}
			evt, err := parse(chat, wm)
			if err != nil || evt == nil {
				p.Log.Debug().Err(err).Msg("history message parse failed")
				continue
			}
			ev, ok := Normalize(evt)
			if !ok {
				continue
			}
			ev.Backfill = backfill
			evs = append(evs, histEvent{ev, evt.Info.Chat})
		}
		oldestFirst(evs)
		for _, he := range evs {
			if c := p.ingest(ctx, he.ev, he.chat, false); c != "" {
				saved[c]++
			}
		}
	}
	return saved
}

// histEvent is a normalized history message with its chat as received.
type histEvent struct {
	ev   model.Event
	chat types.JID
}

// oldestFirst sorts evs by time. WhatsApp times have a resolution of one second, so messages of
// the same second keep their order, reversed if the phone sent the newest first.
func oldestFirst(evs []histEvent) {
	if n := len(evs); n > 1 && evs[0].ev.TS.After(evs[n-1].ev.TS) {
		slices.Reverse(evs)
	}
	slices.SortStableFunc(evs, func(a, b histEvent) int { return a.ev.TS.Compare(b.ev.TS) })
}

func (p *Pipeline) storeHistoryLIDs(ctx context.Context, hs *waHistorySync.HistorySync) {
	if p.LIDMap == nil {
		return
	}
	n := 0
	for _, m := range hs.GetPhoneNumberToLidMappings() {
		lid, err1 := types.ParseJID(m.GetLidJID())
		pn, err2 := types.ParseJID(m.GetPnJID())
		if err1 != nil || err2 != nil {
			continue
		}
		lid, pn = lid.ToNonAD(), pn.ToNonAD()
		if lid.Server != types.HiddenUserServer || lid.User == "" || pn.Server != types.DefaultUserServer || pn.User == "" {
			continue
		}
		if err := p.LIDMap.PutLIDMapping(ctx, lid.String(), pn.String()); err != nil {
			p.Log.Warn().Err(err).Msg("history lid mapping write failed")
			continue
		}
		n++
	}
	if n > 0 {
		p.Log.Debug().Int("n", n).Msg("history lid mappings stored")
	}
}
