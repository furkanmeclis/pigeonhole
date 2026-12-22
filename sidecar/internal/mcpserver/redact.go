package mcpserver

import (
	"slices"

	"go.mau.fi/whatsmeow/types"

	"github.com/furkanmeclis/pigeonhole/sidecar/internal/ext/redact"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/model"
)

// masker applies the sensitive-data masking extension to what one tool call returns. A
// chat is masked when masking applies to any of the agent's projects the chat is in now
// (via the gate). It never changes stored data or the events it is given: masked parts are
// copies. Off (or no Deps.Redact) it returns everything unchanged.
type masker struct {
	s     *Server
	c     *call
	cfg   redact.Config
	on    bool
	ids   []string        // the agent's active project ids
	chats map[string]bool // chat → masked
	n     int             // values replaced
}

func (s *Server) newMasker(c *call) *masker {
	m := &masker{s: s, c: c, chats: map[string]bool{}}
	if s.d.Redact == nil {
		return m
	}
	m.cfg = s.d.Redact(c.ctx)
	if !m.cfg.Enabled {
		return m
	}
	ids, err := s.agentProjectIDs(c)
	if err != nil {
		// Cannot tell which projects apply: mask (fail closed).
		m.on, m.ids = true, nil
		return m
	}
	m.on, m.ids = true, ids
	return m
}

func (m *masker) applies(chat string) bool {
	if !m.on {
		return false
	}
	if v, ok := m.chats[chat]; ok {
		return v
	}
	v := true // unparsable chat or unknown agent projects: mask
	if m.ids != nil {
		if j, err := types.ParseJID(chat); err == nil {
			var shared []string
			for _, p := range m.s.d.Gate.Projects(m.c.ctx, j) {
				if slices.Contains(m.ids, p) {
					shared = append(shared, p)
				}
			}
			v = m.cfg.Applies(shared)
		}
	}
	m.chats[chat] = v
	return v
}

func (m *masker) event(ev model.Event) model.Event {
	if !m.applies(ev.Chat) {
		return ev
	}
	out, n := m.cfg.MaskEvent(ev)
	m.n += n
	return out
}

func (m *masker) transcript(chat string, t model.Transcript) model.Transcript {
	if !m.applies(chat) {
		return t
	}
	out, n := m.cfg.MaskTranscript(t)
	m.n += n
	return out
}

// note records how many values were masked (counts only) in the call's audit detail.
func (m *masker) note(c *call) {
	if m.n > 0 {
		c.note("redacted=%d", m.n)
	}
}
