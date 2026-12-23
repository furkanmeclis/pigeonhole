package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"go.mau.fi/whatsmeow/types"

	"github.com/furkanmeclis/pigeonhole/sidecar/internal/model"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/quiet"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/store"
)

// Send queue limits (quiet hours with the owner's "queue" option).
const (
	// QueueTTL is how long a queued send may wait; after that it expires unsent.
	QueueTTL = 72 * time.Hour
	// QueuePerAgent and QueueTotal cap pending sends.
	QueuePerAgent = 20
	QueueTotal    = 100
	// queuePoll is how often the queue is checked (also woken on changes).
	queuePoll = 10 * time.Second
)

// quietNote is what hello tells an agent while quiet hours are on.
const quietNote = "The owner's quiet hours limit when you may send (see quiet_hours: open, until). While sending is closed, send_message, send_reaction, send_media and mark_read are refused with the time sending reopens, or, if the owner allows it, queued (queued=true, queue_id, sends_at) and sent automatically when it reopens."

// queuedPayload is what a queued send needs to go out later. It is stored in the send queue
// until the send is final, then wiped; it never goes into the audit log.
type queuedPayload struct {
	Text      string `json:"text,omitempty"`
	ReplyTo   string `json:"reply_to,omitempty"`
	MessageID string `json:"message_id,omitempty"`
	Emoji     string `json:"emoji,omitempty"`
	Data      []byte `json:"data,omitempty"`
	Kind      string `json:"kind,omitempty"`
	Mime      string `json:"mime,omitempty"`
	Caption   string `json:"caption,omitempty"`
}

// held is a send put in the queue.
type held struct {
	id      string
	sendsAt time.Time
}

func (h *held) out() heldOut {
	if h == nil {
		return heldOut{}
	}
	at := h.sendsAt
	return heldOut{Queued: true, QueueID: h.id, SendsAt: &at}
}

func eventID(e *model.Event) string {
	if e == nil {
		return ""
	}
	return e.ID
}

func (s *Server) quietConfig(ctx context.Context) quiet.Config {
	if s.d.Quiet == nil {
		return quiet.Default()
	}
	return s.d.Quiet(ctx)
}

// QuietState is quiet hours now (for hello and the control API).
func (s *Server) QuietState(ctx context.Context) quiet.State {
	return s.quietConfig(ctx).StateAt(s.d.Clock())
}

// quietClosed refuses a send while quiet hours close sending (temporary: a queued send stays
// queued).
func (s *Server) quietClosed(c *call) error {
	st := s.quietConfig(c.ctx).StateAt(s.d.Clock())
	if st.Open {
		return nil
	}
	return &toolErr{msg: quiet.ClosedMessage(st), audit: "quiet_hours", denied: true, retry: true}
}

// holdForQuiet runs right before a send goes out. While sending is open it returns nil, nil.
// While quiet hours close it, the send is refused with the reopening time or, with the owner's
// queue option, stored and returned as held. The kill switch is checked first: a stopped app
// queues nothing.
func (s *Server) holdForQuiet(c *call, tool string, chat types.JID, p queuedPayload) (*held, error) {
	cfg := s.quietConfig(c.ctx)
	now := s.d.Clock()
	st := cfg.StateAt(now)
	if st.Open {
		return nil, nil
	}
	if s.d.Limiter.Killed() {
		return nil, denied(msgKillSwitch)
	}
	if !cfg.Queue || st.Until == nil {
		return nil, deniedAudit(quiet.ClosedMessage(st), "quiet_hours")
	}
	b, err := json.Marshal(p)
	if err != nil {
		return nil, err
	}
	q, err := s.d.Store.QueueSend(context.WithoutCancel(c.ctx), store.QueuedSend{AgentID: c.agent.ID, Tool: tool, Chat: chat.String(),
		Payload: b, CreatedAt: now, ExpiresAt: now.Add(QueueTTL)}, QueuePerAgent, QueueTotal)
	if errors.Is(err, store.ErrQueueFull) {
		return nil, deniedAudit(quiet.ClosedMessage(st)+" The send queue is full.", "quiet_hours queue_full")
	}
	if err != nil {
		return nil, err
	}
	c.note("queued=%s", q.ID)
	s.audit(c.ctx, store.Entry{Actor: c.agent.Name, Action: "queue.add", Target: chat.String(), Result: "queued",
		Detail: fmt.Sprintf("queue=%s tool=%s size=%d sends_at=%s", q.ID, tool, q.Size, st.Until.Format(time.RFC3339))})
	s.queueChanged()
	return &held{id: q.ID, sendsAt: *st.Until}, nil
}

func (s *Server) queueChanged() {
	if s.d.OnQueue != nil {
		s.d.OnQueue()
	}
	s.WakeQueue()
}

// WakeQueue makes RunQueue look at the queue now (after a configuration change).
func (s *Server) WakeQueue() {
	select {
	case s.queueWake <- struct{}{}:
	default:
	}
}

// RunQueue sends queued sends when sending opens, until ctx is done. A send that was being
// sent when the process last stopped is marked failed, never sent twice.
func (s *Server) RunQueue(ctx context.Context) {
	if rec, err := s.d.Store.RecoverSends(ctx, s.d.Clock()); err != nil {
		s.d.Log.Error().Err(err).Msg("mcp: send queue recovery failed")
	} else {
		for _, q := range rec {
			s.audit(ctx, store.Entry{Actor: q.AgentName, Action: "queue.fail", Target: q.Chat, Result: "error",
				Detail: fmt.Sprintf("queue=%s tool=%s reason=interrupted", q.ID, q.Tool)})
		}
		if len(rec) > 0 && s.d.OnQueue != nil {
			s.d.OnQueue()
		}
	}
	t := time.NewTicker(queuePoll)
	defer t.Stop()
	for {
		s.ProcessQueue(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-s.queueWake:
		}
	}
}

// ProcessQueue makes one pass: expired sends are dropped; while sending is open, pending sends
// go out oldest first, each checked again like a live send (agent still allowed and
// read+write, chat still in its projects, kill switch, quiet hours, rate limits). A send held
// back by a rate limit or quiet hours stays queued; any other refusal fails it.
func (s *Server) ProcessQueue(ctx context.Context) {
	s.queueMu.Lock()
	defer s.queueMu.Unlock()
	changed := false
	defer func() {
		if changed && s.d.OnQueue != nil {
			s.d.OnQueue()
		}
	}()
	exp, err := s.d.Store.ExpireSends(ctx, s.d.Clock())
	if err != nil && ctx.Err() == nil {
		s.d.Log.Error().Err(err).Msg("mcp: send queue expiry failed")
	}
	for _, q := range exp {
		changed = true
		s.audit(ctx, store.Entry{Actor: q.AgentName, Action: "queue.expire", Target: q.Chat, Result: "expired",
			Detail: fmt.Sprintf("queue=%s tool=%s", q.ID, q.Tool)})
	}
	if !s.quietConfig(ctx).Open(s.d.Clock()) {
		return
	}
	pend, err := s.d.Store.PendingSends(ctx)
	if err != nil {
		if ctx.Err() == nil {
			s.d.Log.Error().Err(err).Msg("mcp: send queue read failed")
		}
		return
	}
	for _, q := range pend {
		if ctx.Err() != nil || !s.quietConfig(ctx).Open(s.d.Clock()) {
			return
		}
		ok, err := s.d.Store.ClaimSend(ctx, q.ID, s.d.Clock())
		if err != nil || !ok {
			continue
		}
		changed = true
		s.releaseOne(ctx, q)
	}
}

// releaseOne sends one claimed send and records the outcome.
func (s *Server) releaseOne(ctx context.Context, q store.QueuedSend) {
	finish := func(status, result, action, detail string) {
		if err := s.d.Store.FinishSend(context.WithoutCancel(ctx), q.ID, status, detail, s.d.Clock()); err != nil {
			s.d.Log.Error().Err(err).Msg("mcp: send queue update failed")
		}
		d := fmt.Sprintf("queue=%s tool=%s", q.ID, q.Tool)
		if detail != "" {
			d += " " + detail
		}
		s.audit(ctx, store.Entry{Actor: q.AgentName, Action: action, Target: q.Chat, Result: result, Detail: d})
	}
	ag, err := s.d.Store.AgentByID(ctx, q.AgentID)
	if err != nil {
		finish(store.QueueFailed, "denied", "queue.fail", "reason=agent revoked")
		return
	}
	c := &call{ctx: ctx, agent: ag, target: q.Chat}
	msgID, err := s.deliverQueued(c, q)
	var te *toolErr
	switch {
	case err == nil:
		d := ""
		if msgID != "" {
			d = "sent=" + msgID
		}
		finish(store.QueueSent, "ok", "queue.sent", d)
	case errors.As(err, &te) && te.retry:
		if uerr := s.d.Store.UnclaimSend(context.WithoutCancel(ctx), q.ID, s.d.Clock()); uerr != nil {
			s.d.Log.Error().Err(uerr).Msg("mcp: send queue update failed")
		}
	default:
		reason := "internal error"
		if errors.As(err, &te) {
			reason = te.msg
			if te.audit != "" {
				reason = te.audit
			}
		} else {
			s.d.Log.Error().Err(err).Str("tool", q.Tool).Msg("mcp: queued send failed")
		}
		finish(store.QueueFailed, "error", "queue.fail", "reason="+oneLine(reason))
	}
}

// deliverQueued re-resolves a queued send against the agent's current access and sends it.
func (s *Server) deliverQueued(c *call, q store.QueuedSend) (string, error) {
	var p queuedPayload
	if err := json.Unmarshal(q.Payload, &p); err != nil {
		return "", failed("queued send unreadable")
	}
	if !c.agent.CanWrite {
		return "", denied(msgReadOnly)
	}
	chat, err := types.ParseJID(q.Chat)
	if err != nil {
		return "", denied(msgNotPermitted)
	}
	ids, err := s.agentProjectIDs(c)
	if err != nil {
		return "", err
	}
	if !s.d.Gate.CanSend(ids, chat) {
		return "", denied(msgNotPermitted)
	}
	target := func(id, wrong string) (*model.Event, error) {
		if id == "" {
			return nil, nil
		}
		ev, _, err := s.resolveMessage(c, ids, id, chat, wrong)
		if err != nil {
			return nil, err
		}
		return &ev, nil
	}
	switch q.Tool {
	case "send_message":
		reply, err := target(p.ReplyTo, msgReplyOtherChat)
		if err != nil {
			return "", err
		}
		return s.deliverText(c, chat, p.Text, reply)
	case "send_media":
		reply, err := target(p.ReplyTo, msgReplyOtherChat)
		if err != nil {
			return "", err
		}
		return s.deliverMedia(c, chat, p, reply)
	case "send_reaction", "mark_read":
		ev, err := target(p.MessageID, msgNotInChat)
		if err != nil {
			return "", err
		}
		if ev == nil {
			return "", denied(msgNotFound)
		}
		if q.Tool == "mark_read" {
			return "", s.deliverRead(c, chat, *ev)
		}
		return "", s.deliverReaction(c, chat, *ev, p.Emoji)
	}
	return "", failed("unknown queued tool")
}

// quietHint ends the description of every send tool.
const quietHint = " During the owner's quiet hours (hello: quiet_hours) it is refused with the time sending reopens, or queued (queued=true, queue_id, sends_at) if the owner allows queueing."
