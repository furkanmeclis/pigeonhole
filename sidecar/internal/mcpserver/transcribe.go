package mcpserver

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"go.mau.fi/whatsmeow/types"

	"github.com/furkanmeclis/pigeonhole/sidecar/internal/ext/transcribe"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/model"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/store"
)

const (
	transcribePerHour = 10
	maxKeyframe       = 12

	msgTranscribeOff   = "transcription is off for this chat"
	msgNoAudioVideo    = "message has no audio or video"
	msgTranscribeBusy  = "transcription queue is full, try later"
	msgTranscribeLimit = "rate limited: transcribe allows 10 per hour"
)

type transcriptOut struct {
	Chat       string            `json:"chat"`
	MessageID  string            `json:"message_id"`
	Status     string            `json:"status"` // done | failed | cancelled | pending | none
	Transcript *model.Transcript `json:"transcript,omitempty"`
}

type queuedOut struct {
	Chat      string `json:"chat"`
	MessageID string `json:"message_id"`
	Status    string `json:"status"` // queued
}

// findMessage resolves message_id (and the optional chat) within the agent's chats.
func (s *Server) findMessage(c *call, in messageIn) (model.Event, types.JID, []string, error) {
	c.target = clip(in.MessageID, maxIDLen)
	ids, err := s.agentProjectIDs(c)
	if err != nil {
		return model.Event{}, types.JID{}, nil, err
	}
	want, err := s.messageChat(c, ids, in.Chat)
	if err != nil {
		return model.Event{}, types.JID{}, nil, err
	}
	ev, chat, err := s.resolveMessage(c, ids, in.MessageID, want, msgNotInChat)
	if err != nil {
		return model.Event{}, types.JID{}, nil, err
	}
	c.target = chat.String()
	c.note("message=%s", ev.ID)
	return ev, chat, ids, nil
}

func (s *Server) getTranscript(c *call, in messageIn) (*mcp.CallToolResult, transcriptOut, error) {
	ev, chat, _, err := s.findMessage(c, in)
	if err != nil {
		return nil, transcriptOut{}, err
	}
	status, t, _, err := s.d.Store.TranscriptState(c.ctx, ev.Chat, ev.ID)
	if err != nil {
		return nil, transcriptOut{}, err
	}
	out := transcriptOut{Chat: chat.String(), MessageID: ev.ID, Status: status}
	mk := s.newMasker(c)
	if status != "none" && status != "pending" {
		t = mk.transcript(ev.Chat, t)
		out.Transcript = &t
	}
	c.note("status=%s", status)
	mk.note(c)
	return nil, out, nil
}

func isAudioVideo(ev model.Event) bool {
	if ev.Media == nil || ev.Revoked {
		return false
	}
	switch ev.Media.Kind {
	case "audio", "voice", "video":
		return true
	}
	return false
}

func (s *Server) transcribe(c *call, in messageIn) (*mcp.CallToolResult, queuedOut, error) {
	ev, chat, agentIDs, err := s.findMessage(c, in)
	if err != nil {
		return nil, queuedOut{}, err
	}
	var shared []string
	for _, p := range s.d.Gate.Projects(c.ctx, chat) {
		if slices.Contains(agentIDs, p) {
			shared = append(shared, p)
		}
	}
	if s.d.Transcriber == nil || !s.d.Transcriber.Enabled(shared) {
		return nil, queuedOut{}, denied(msgTranscribeOff)
	}
	if !isAudioVideo(ev) {
		return nil, queuedOut{}, failed(msgNoAudioVideo)
	}
	if !s.transcribeAllowed(c.agent.ID) {
		return nil, queuedOut{}, denied(msgTranscribeLimit)
	}
	switch err := s.d.Transcriber.Enqueue(c.ctx, ev.Chat, ev.ID); {
	case err == nil:
	case errors.Is(err, transcribe.ErrDisabled):
		return nil, queuedOut{}, denied(msgTranscribeOff)
	case errors.Is(err, transcribe.ErrNoMedia):
		return nil, queuedOut{}, failed(msgNoAudioVideo)
	case errors.Is(err, transcribe.ErrBusy):
		return nil, queuedOut{}, failed(msgTranscribeBusy)
	case errors.Is(err, store.ErrNotFound):
		return nil, queuedOut{}, denied(msgNotFound)
	default:
		return nil, queuedOut{}, err
	}
	s.transcribeRecord(c.agent.ID)
	return nil, queuedOut{Chat: chat.String(), MessageID: ev.ID, Status: "queued"}, nil
}

func (s *Server) txClock() time.Time {
	if s.txNow != nil {
		return s.txNow()
	}
	return time.Now()
}

// transcribeAllowed reports whether agentID has made fewer than 10 queued calls in the
// last hour (in-memory sliding window).
func (s *Server) transcribeAllowed(agentID string) bool {
	now := s.txClock()
	s.txMu.Lock()
	defer s.txMu.Unlock()
	if s.txCalls == nil {
		s.txCalls = map[string][]time.Time{}
	}
	ts := s.txCalls[agentID]
	i := 0
	for i < len(ts) && now.Sub(ts[i]) >= time.Hour {
		i++
	}
	ts = ts[i:]
	if len(ts) == 0 {
		delete(s.txCalls, agentID)
	} else {
		s.txCalls[agentID] = ts
	}
	return len(ts) < transcribePerHour
}

func (s *Server) transcribeRecord(agentID string) {
	now := s.txClock()
	s.txMu.Lock()
	if s.txCalls == nil {
		s.txCalls = map[string][]time.Time{}
	}
	s.txCalls[agentID] = append(s.txCalls[agentID], now)
	s.txMu.Unlock()
}

// keyframe serves keyframe k (1-based) of a transcribed video, inline as JPEG. The file must
// lie inside the media dir.
func (s *Server) keyframe(c *call, ev model.Event, chat types.JID, k int) (*mcp.CallToolResult, mediaOut, error) {
	c.note("keyframe=%d", k)
	if k < 1 || k > maxKeyframe {
		return nil, mediaOut{}, failed("media unavailable")
	}
	status, _, dir, err := s.d.Store.TranscriptState(c.ctx, ev.Chat, ev.ID)
	if err != nil {
		return nil, mediaOut{}, err
	}
	if status != "done" || dir == "" {
		return nil, mediaOut{}, failed("media unavailable")
	}
	path := filepath.Join(dir, fmt.Sprintf("%02d.jpg", k))
	if !insideDir(s.d.MediaDir, path) {
		return nil, mediaOut{}, failed("media unavailable")
	}
	st, err := os.Stat(path)
	if err != nil || !st.Mode().IsRegular() || st.Size() > maxInlineImage {
		return nil, mediaOut{}, failed("media unavailable")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, mediaOut{}, failed("media unavailable")
	}
	out := mediaOut{Chat: chat.String(), MessageID: ev.ID, Kind: "keyframe", Mime: "image/jpeg", Size: st.Size(), Path: path}
	meta, _ := json.Marshal(out)
	c.note("inline=true")
	return &mcp.CallToolResult{Content: []mcp.Content{
		&mcp.ImageContent{Data: data, MIMEType: "image/jpeg"},
		&mcp.TextContent{Text: string(meta)},
	}}, out, nil
}
