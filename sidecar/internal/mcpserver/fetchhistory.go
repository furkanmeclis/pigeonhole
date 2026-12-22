package mcpserver

import (
	"errors"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/furkanmeclis/pigeonhole/sidecar/internal/histfill"
)

const (
	fetchPerHour    = 3
	fetchDefaultDay = 7
	msgFetchOff     = "fetch_history is not available"
	msgFetchLimit   = "fetch_history limit reached (3 per hour); try again later"
	msgFetchBusy    = "a history request for this chat is already running; wait for history_filled or history_fill_failed"
	msgNotConnected = "WhatsApp is not connected; try again when it is"
)

// fetchHistory asks the linked phone for older messages of an allowed chat. The answer takes
// the normal history-sync path (gate, then store), so only allowed chats are ever stored.
func (s *Server) fetchHistory(c *call, in fetchHistoryIn) (*mcp.CallToolResult, fetchHistoryOut, error) {
	ids, err := s.agentProjectIDs(c)
	if err != nil {
		return nil, fetchHistoryOut{}, err
	}
	chat, err := s.parseChat(c.ctx, in.Chat)
	if err != nil {
		return nil, fetchHistoryOut{}, err
	}
	c.target = chat.String()
	if !s.chatAllowed(c.ctx, ids, chat) {
		return nil, fetchHistoryOut{}, denied(msgNotPermitted)
	}
	days := in.Days
	if days == 0 {
		days = fetchDefaultDay
	}
	if days < 1 || days > maxDays {
		return nil, fetchHistoryOut{}, failed("days must be 1-30")
	}
	c.note("days=%d", days)
	if s.d.History == nil {
		return nil, fetchHistoryOut{}, failed(msgFetchOff)
	}
	if !s.fetchAllowed(c.agent.ID) {
		return nil, fetchHistoryOut{}, denied(msgFetchLimit)
	}
	since := s.d.Clock().Add(-time.Duration(days) * 24 * time.Hour)
	st, err := s.d.History.Start(c.ctx, chat, since, c.agent.Name)
	switch {
	case errors.Is(err, histfill.ErrBusy):
		return nil, fetchHistoryOut{}, failed(msgFetchBusy)
	case errors.Is(err, histfill.ErrNotConnected):
		return nil, fetchHistoryOut{}, failed(msgNotConnected)
	case err != nil:
		return nil, fetchHistoryOut{}, err
	}
	if st == histfill.Requested {
		s.fetchRecord(c.agent.ID)
	}
	c.note("status=%s", st)
	return nil, fetchHistoryOut{Chat: chat.String(), Status: string(st), Since: since.UTC().Format(time.RFC3339)}, nil
}

// fetchAllowed reports whether agentID sent fewer than fetchPerHour requests in the last hour.
func (s *Server) fetchAllowed(agentID string) bool {
	now := s.txClock()
	s.fhMu.Lock()
	defer s.fhMu.Unlock()
	if s.fhCalls == nil {
		s.fhCalls = map[string][]time.Time{}
	}
	ts := s.fhCalls[agentID]
	i := 0
	for i < len(ts) && now.Sub(ts[i]) >= time.Hour {
		i++
	}
	ts = ts[i:]
	if len(ts) == 0 {
		delete(s.fhCalls, agentID)
	} else {
		s.fhCalls[agentID] = ts
	}
	return len(ts) < fetchPerHour
}

func (s *Server) fetchRecord(agentID string) {
	now := s.txClock()
	s.fhMu.Lock()
	if s.fhCalls == nil {
		s.fhCalls = map[string][]time.Time{}
	}
	s.fhCalls[agentID] = append(s.fhCalls[agentID], now)
	s.fhMu.Unlock()
}
