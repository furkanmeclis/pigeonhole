// Package histfill asks the linked phone for older messages of an allowed chat (WhatsApp
// on-demand history sync) and reports the outcome to the chat's monitors.
//
// The phone answers with an ON_DEMAND history sync that takes the normal history path: the
// ingest pipeline filters it through the gate and stores only allowed chats. This package
// only sends the request, counts what was stored for the chat (Filled) and publishes a
// history_filled or history_fill_failed event. It never sees message content.
package histfill

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"time"

	"go.mau.fi/whatsmeow/types"

	"github.com/furkanmeclis/pigeonhole/sidecar/internal/model"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/store"
)

// Defaults.
const (
	DefaultTimeout = 60 * time.Second
	BatchSize      = 50 // messages per request (whatsmeow's recommendation)
	MaxRounds      = 6  // requests per fetch_history call (up to 300 messages)
)

// Failure reasons (history_fill_failed).
const (
	ReasonNotConnected = "not_connected" // WhatsApp is not connected
	ReasonSendFailed   = "send_failed"   // the request could not be sent
	ReasonNoResponse   = "no_response"   // the phone did not answer in time (offline?)
)

// Errors.
var (
	ErrBusy         = errors.New("a history request for this chat is already running")
	ErrNotConnected = errors.New("whatsapp is not connected")
)

// Requester sends the on-demand history request (*wa.Client). anchor is the oldest stored
// message of the chat; nil when none is stored.
type Requester interface {
	RequestHistory(ctx context.Context, chat types.JID, anchor *model.Event, count int) error
}

// Store finds the oldest stored message of a chat (*store.DB).
type Store interface {
	OldestMessage(ctx context.Context, chat string) (model.Event, bool, error)
	Audit(ctx context.Context, e store.Entry) error
}

// Gate tells the chat's projects at publish time (*gate.Gate).
type Gate interface {
	Projects(ctx context.Context, chat types.JID) []string
}

// Publisher fans events out to monitors (*monitor.Hub).
type Publisher interface {
	Publish(ev model.Event, projectIDs []string)
}

// Deps are the Filler's collaborators.
type Deps struct {
	Req     Requester
	Store   Store
	Gate    Gate
	Hub     Publisher
	Timeout time.Duration    // <= 0: DefaultTimeout
	Now     func() time.Time // nil: time.Now
	// AfterFunc runs f after d (nil: time.AfterFunc); returns a stop function. Test seam.
	AfterFunc func(d time.Duration, f func()) (stop func() bool)
}

type job struct {
	chat   types.JID
	since  time.Time
	actor  string
	total  int
	rounds int
	stop   func() bool
	seq    int
}

// Filler runs at most one request per chat at a time. Use New.
type Filler struct {
	d       Deps
	mu      sync.Mutex
	pending map[string]*job
	seq     int
}

// New returns a Filler.
func New(d Deps) *Filler {
	if d.Timeout <= 0 {
		d.Timeout = DefaultTimeout
	}
	if d.Now == nil {
		d.Now = time.Now
	}
	if d.AfterFunc == nil {
		d.AfterFunc = func(dur time.Duration, f func()) func() bool { return time.AfterFunc(dur, f).Stop }
	}
	return &Filler{d: d, pending: map[string]*job{}}
}

// Status is what Start reports.
type Status string

// Start outcomes.
const (
	Requested     Status = "requested"      // the request was sent; an event follows
	AlreadyStored Status = "already_stored" // stored messages already reach back to since
)

// Start asks the phone for messages of chat (canonical, allowed: the caller checked) going
// back to since. actor is the agent name for the outcome's audit row. On a send failure it
// publishes history_fill_failed and returns the error.
func (f *Filler) Start(ctx context.Context, chat types.JID, since time.Time, actor string) (Status, error) {
	key := chat.String()
	f.mu.Lock()
	if _, busy := f.pending[key]; busy {
		f.mu.Unlock()
		return "", ErrBusy
	}
	j := &job{chat: chat, since: since, actor: actor}
	f.pending[key] = j
	f.mu.Unlock()

	oldest, ok, err := f.d.Store.OldestMessage(ctx, key)
	if err != nil {
		f.forget(j)
		return "", err
	}
	if ok && !oldest.TS.After(since) {
		f.forget(j)
		return AlreadyStored, nil
	}
	if err := f.request(ctx, j, oldest, ok); err != nil {
		return "", err
	}
	return Requested, nil
}

func (f *Filler) forget(j *job) {
	f.mu.Lock()
	if f.pending[j.chat.String()] == j {
		delete(f.pending, j.chat.String())
	}
	f.mu.Unlock()
}

// request sends one round; on failure the job ends with history_fill_failed.
func (f *Filler) request(ctx context.Context, j *job, oldest model.Event, ok bool) error {
	var anchor *model.Event
	if ok {
		anchor = &oldest
	}
	f.mu.Lock()
	f.seq++
	seq := f.seq
	j.seq = seq
	j.rounds++
	j.stop = f.d.AfterFunc(f.d.Timeout, func() { f.timeout(j, seq) })
	f.mu.Unlock()
	if err := f.d.Req.RequestHistory(ctx, j.chat, anchor, BatchSize); err != nil {
		reason := ReasonSendFailed
		if errors.Is(err, ErrNotConnected) {
			reason = ReasonNotConnected
		}
		if f.take(j, seq) {
			f.finish(j, reason)
		}
		return err
	}
	return nil
}

// take removes j if its current round is seq (stopping its timer); false if already done.
func (f *Filler) take(j *job, seq int) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.pending[j.chat.String()] != j || j.seq != seq {
		return false
	}
	delete(f.pending, j.chat.String())
	if j.stop != nil {
		j.stop()
	}
	return true
}

func (f *Filler) timeout(j *job, seq int) {
	if !f.take(j, seq) {
		return
	}
	if j.total > 0 { // earlier rounds brought messages: report those
		f.finish(j, "")
		return
	}
	f.finish(j, ReasonNoResponse)
}

// Filled is called after an ON_DEMAND history sync was ingested, with the number of messages
// stored per canonical chat (0 for an allowed chat whose answer held none).
func (f *Filler) Filled(ctx context.Context, counts map[string]int) {
	for chat, n := range counts {
		f.mu.Lock()
		j := f.pending[chat]
		seq := 0
		if j != nil {
			seq = j.seq
		}
		f.mu.Unlock()
		if j == nil || !f.take(j, seq) {
			continue
		}
		j.total += n
		oldest, ok, err := f.d.Store.OldestMessage(ctx, chat)
		more := err == nil && ok && oldest.TS.After(j.since) && n > 0 && j.rounds < MaxRounds
		if !more {
			f.finish(j, "")
			continue
		}
		f.mu.Lock()
		_, busy := f.pending[chat]
		if !busy {
			f.pending[chat] = j
		}
		f.mu.Unlock()
		if busy {
			f.finish(j, "")
			continue
		}
		_ = f.request(ctx, j, oldest, true) // a failure ends the job inside request
	}
}

// finish publishes the outcome (reason "" = history_filled) and audits it.
func (f *Filler) finish(j *job, reason string) {
	ctx := context.Background()
	ev := model.Event{Chat: j.chat.String(), TS: f.d.Now(), Type: "history_filled", History: &model.HistoryFill{Count: j.total}}
	e := store.Entry{Actor: j.actor, Action: "fetch_history.result", Target: j.chat.String(), Result: "ok"}
	e.Detail = "count=" + strconv.Itoa(j.total)
	if reason != "" {
		ev.Type = "history_fill_failed"
		ev.History.Reason = reason
		e.Result, e.Detail = "error", "reason="+reason
	}
	if ps := f.d.Gate.Projects(ctx, j.chat); len(ps) > 0 {
		f.d.Hub.Publish(ev, ps)
	}
	_ = f.d.Store.Audit(ctx, e)
}
