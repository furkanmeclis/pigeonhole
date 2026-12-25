package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"go.mau.fi/whatsmeow/types"

	"github.com/furkanmeclis/pigeonhole/sidecar/internal/alerts"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/limits"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/media"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/model"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/monitor"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/privacy"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/quiet"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/store"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/wa"
)

const (
	maxClient      = 100
	maxPurpose     = 300
	maxText        = 4096
	maxCaption     = 4096
	maxFilename    = 255
	maxIDLen       = 128
	maxInlineImage = 5 << 20
	historyDefault = 50
	historyMax     = 100
	maxDays        = 30
)

// cursorStart is the cursor of a monitor on a project without stored messages: as since it
// replays everything stored after that.
const cursorStart = "start"

// Error messages shown to agents. They never contain message content.
const (
	msgNotPermitted   = "not permitted"
	msgReadOnly       = "read-only agent"
	msgNotFound       = "message not found"
	msgMonNotFound    = "monitor not found (closed, or expired after 10 minutes idle); call open_monitor again with since=<cursor from your last wait_for_messages> to resume without losing messages"
	msgNotInChat      = "message_not_in_chat: message_id is not in that chat"
	msgReplyOtherChat = "reply_to must be in the same chat"
	msgAmbiguousID    = "message_id_ambiguous: this message_id exists in more than one of your chats; pass chat as well"
	msgHistoryHint    = "Pigeonhole has no older messages of this chat stored. The chat may have some: fetch_history asks the phone for them."
	msgUnknownSince   = "unknown_since: since must be a message id from this project or an RFC 3339 time"
	msgKillSwitch     = "Sending is paused by the owner (kill switch). Do not retry; it stays paused until the owner turns the kill switch off."
	msgAccessPaused   = "Agent access is paused by the owner. Do not retry; it stays paused until the owner turns the kill switch off."
)

// toolErr is a tool failure. denied marks policy refusals (audit result "denied").
type toolErr struct {
	msg    string // shown to the agent
	audit  string // audit detail reason ("" = msg)
	denied bool
	// retry: the refusal is temporary (rate limit, quiet hours); a queued send stays queued.
	retry bool
}

func (e *toolErr) Error() string { return e.msg }

func denied(msg string) error { return &toolErr{msg: msg, denied: true} }

func deniedAudit(msg, auditReason string) error {
	return &toolErr{msg: msg, audit: auditReason, denied: true}
}

func failed(msg string) error { return &toolErr{msg: msg} }

func failedf(format string, a ...any) error { return &toolErr{msg: fmt.Sprintf(format, a...)} }

// call is the per-invocation context handed to tool bodies.
type call struct {
	ctx    context.Context
	agent  store.Agent
	token  string
	sid    string
	target string // audit target
	detail []string
}

func (c *call) note(format string, a ...any) { c.detail = append(c.detail, fmt.Sprintf(format, a...)) }

// tool adapts a tool body into an SDK handler that audits the outcome exactly once.
func tool[In, Out any](s *Server, name string, fn func(c *call, in In) (*mcp.CallToolResult, Out, error)) mcp.ToolHandlerFor[In, Out] {
	return func(ctx context.Context, req *mcp.CallToolRequest, in In) (*mcp.CallToolResult, Out, error) {
		var zero Out
		markDone := func() {
			if rec, ok := ctx.Value(auditCtxKey).(*auditRec); ok {
				rec.done = true
			}
		}
		ag, tok, ok := agentFrom(req.Extra)
		if !ok {
			markDone()
			s.audit(ctx, store.Entry{Actor: "anonymous", Action: name, Result: "denied", Detail: "unauthenticated"})
			return nil, zero, errors.New("unauthorized")
		}
		c := &call{ctx: ctx, agent: ag, token: tok}
		if req.Session != nil {
			c.sid = req.Session.ID()
		}
		var res *mcp.CallToolResult
		var out Out
		var err error
		if name != "hello" && s.readsBlocked() {
			err = denied(msgAccessPaused)
		} else {
			res, out, err = fn(c, in)
		}
		e := store.Entry{Actor: ag.Name, Action: name, Target: c.target, Result: "ok"}
		detail := c.detail
		if err != nil {
			var te *toolErr
			if !errors.As(err, &te) && ctx.Err() != nil {
				// The client closed the connection or cancelled the call: not a fault.
				s.d.Log.Debug().Str("tool", name).Msg("mcp: call cancelled by the client")
				te = &toolErr{msg: "cancelled by the client"}
			} else if te == nil {
				s.d.Log.Error().Err(err).Str("tool", name).Msg("mcp: tool failed")
				te = &toolErr{msg: "internal error"}
			}
			e.Result = "error"
			if te.denied {
				e.Result = "denied"
			}
			reason := te.audit
			if reason == "" {
				reason = te.msg
			}
			detail = append(detail, "reason="+reason)
			err = errors.New(te.msg)
		}
		e.Detail = strings.Join(detail, "; ")
		markDone()
		s.audit(ctx, e)
		if err != nil {
			return nil, zero, err
		}
		return res, out, nil
	}
}

// readsBlocked reports whether the owner paused all agent access (kill switch on with
// "also block reading"): every tool but hello is refused.
func (s *Server) readsBlocked() bool {
	return s.d.Limiter != nil && s.d.Limiter.ReadsBlocked()
}

// ---------------------------------------------------------------------------
// Scoping helpers

// agentProjects returns the agent's granted projects that are not archived (computed per call).
func (s *Server) agentProjects(c *call) ([]store.Project, []string, error) {
	all, err := s.d.Store.ListProjects(c.ctx, false)
	if err != nil {
		return nil, nil, err
	}
	var ps []store.Project
	var ids []string
	for _, p := range all {
		if slices.Contains(c.agent.ProjectIDs, p.ID) {
			ps = append(ps, p)
			ids = append(ids, p.ID)
		}
	}
	return ps, ids, nil
}

func (s *Server) agentProjectIDs(c *call) ([]string, error) {
	_, ids, err := s.agentProjects(c)
	return ids, err
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// parseChat accepts "+905321234567", "905321234567", "...@s.whatsapp.net", "...@g.us",
// "...@lid" and returns the gate-canonical JID.
func (s *Server) parseChat(ctx context.Context, raw string) (types.JID, error) {
	v := strings.TrimSpace(raw)
	var j types.JID
	switch {
	case v == "":
		return types.JID{}, failed("chat is required")
	case strings.Contains(v, "@"):
		pj, err := types.ParseJID(v)
		if err != nil || pj.User == "" {
			return types.JID{}, failed("invalid chat")
		}
		switch pj.Server {
		case types.DefaultUserServer, types.GroupServer, types.HiddenUserServer:
		default:
			return types.JID{}, failed("invalid chat")
		}
		j = pj
	default:
		num := strings.TrimPrefix(v, "+")
		if !isDigits(num) || len(num) < 5 || len(num) > 20 {
			return types.JID{}, failed("invalid chat")
		}
		j = types.NewJID(num, types.DefaultUserServer)
	}
	cj, ok := s.d.Gate.Canonical(ctx, j)
	if !ok {
		return types.JID{}, denied(msgNotPermitted)
	}
	return cj, nil
}

func intersects(a, b []string) bool {
	for _, x := range a {
		if x != "" && slices.Contains(b, x) {
			return true
		}
	}
	return false
}

// chatAllowed reports whether chat belongs to one of the agent's active projects.
func (s *Server) chatAllowed(ctx context.Context, agentProjects []string, chat types.JID) bool {
	return intersects(s.d.Gate.Projects(ctx, chat), agentProjects)
}

// resolveMessage loads a message the agent may see. Message ids are only unique per chat:
// with a chat (non-zero JID, already canonical) only rows whose canonical chat is that chat
// match, and an id that exists only in another of the agent's chats yields wrongChat.
// Without a chat, an id held by several of the agent's chats is refused as ambiguous. Missing and foreign ids yield the
// same error (no existence leak).
func (s *Server) resolveMessage(c *call, agentProjects []string, id string, chat types.JID, wrongChat string) (model.Event, types.JID, error) {
	id = strings.TrimSpace(id)
	if id == "" || len(id) > maxIDLen {
		return model.Event{}, types.JID{}, denied(msgNotFound)
	}
	if !chat.IsEmpty() && !s.chatAllowed(c.ctx, agentProjects, chat) {
		return model.Event{}, types.JID{}, denied(msgNotPermitted)
	}
	vis, foreign, err := s.visibleMessages(c, agentProjects, id)
	if err != nil {
		return model.Event{}, types.JID{}, err
	}
	if !chat.IsEmpty() {
		// Rows are matched by their canonical chat: a row stored under a LID chat counts.
		for _, v := range vis {
			if v.chat == chat {
				return v.ev, v.chat, nil
			}
		}
		if len(vis) > 0 {
			return model.Event{}, types.JID{}, denied(wrongChat)
		}
		vis = nil
	}
	switch {
	case len(vis) == 1:
		return vis[0].ev, vis[0].chat, nil
	case len(vis) > 1:
		return model.Event{}, types.JID{}, failed(msgAmbiguousID)
	case foreign:
		return model.Event{}, types.JID{}, deniedAudit(msgNotFound, "message not found (chat not permitted)")
	}
	return model.Event{}, types.JID{}, denied(msgNotFound)
}

type visibleMsg struct {
	ev   model.Event
	chat types.JID
}

// visibleMessages returns the stored messages with id in the agent's chats (one per
// canonical chat: a LID-stored and a PN-stored row of one chat are the same chat); foreign reports
// that the id also exists in a chat the agent may not see.
func (s *Server) visibleMessages(c *call, agentProjects []string, id string) ([]visibleMsg, bool, error) {
	evs, err := s.d.Store.MessagesByID(c.ctx, id)
	if err != nil {
		return nil, false, err
	}
	var out []visibleMsg
	foreign := false
	for _, ev := range evs {
		pj, err := types.ParseJID(ev.Chat)
		if err != nil {
			foreign = true
			continue
		}
		chat, ok := s.d.Gate.Canonical(c.ctx, pj)
		if !ok || !s.chatAllowed(c.ctx, agentProjects, chat) {
			foreign = true
			continue
		}
		if !slices.ContainsFunc(out, func(v visibleMsg) bool { return v.chat == chat }) {
			out = append(out, visibleMsg{ev, chat}) // newest row per canonical chat
		}
	}
	return out, foreign, nil
}

// messageChat parses the optional chat argument of tools that act on a message: empty
// means "any of the agent's chats"; otherwise it must be one of the agent's chats.
func (s *Server) messageChat(c *call, agentProjects []string, raw string) (types.JID, error) {
	if strings.TrimSpace(raw) == "" {
		return types.JID{}, nil
	}
	chat, err := s.parseChat(c.ctx, raw)
	if err != nil {
		return types.JID{}, err
	}
	if !s.chatAllowed(c.ctx, agentProjects, chat) {
		return types.JID{}, denied(msgNotPermitted)
	}
	return chat, nil
}

// ---------------------------------------------------------------------------
// Tool I/O types

type projectRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type limitsOut struct {
	AgentPerMinute int `json:"agent_per_minute"`
	AgentPerHour   int `json:"agent_per_hour"`
	ChatPerHour    int `json:"chat_per_hour"`
	AccountPerDay  int `json:"account_per_day"`
	WaitDefaultS   int `json:"wait_default_s"`
	WaitMaxS       int `json:"wait_max_s"`
}

type helloIn struct {
	Client  string `json:"client" jsonschema:"name of the calling client/agent program (max 100 chars)"`
	Purpose string `json:"purpose" jsonschema:"what you intend to do in this session (max 300 chars)"`
}

type helloOut struct {
	Agent    string       `json:"agent"`
	Projects []projectRef `json:"projects"`
	CanWrite bool         `json:"can_write"`
	Limits   limitsOut    `json:"limits"`
	// Extensions lists extensions active for any of the agent's projects; omitted when none.
	Extensions []string `json:"extensions,omitempty"`
	// Features lists core features on for any of the agent's projects (masking,
	// keyword_alerts); omitted when none.
	Features []string `json:"features,omitempty"`
	// Notes explain what active extensions and features change in what the agent reads;
	// omitted when none.
	Notes []string `json:"notes,omitempty"`
	// QuietHours is the owner's quiet hours now: whether agents may send, and until when.
	QuietHours quiet.State `json:"quiet_hours"`
}

type emptyIn struct{}

type memberOut struct {
	Chat        string `json:"chat"`
	Kind        string `json:"kind"`
	DisplayName string `json:"display_name"`
}

type projectOut struct {
	ID      string      `json:"id"`
	Name    string      `json:"name"`
	Members []memberOut `json:"members"`
}

type listProjectsOut struct {
	Projects []projectOut `json:"projects"`
}

type openMonitorIn struct {
	ProjectID  string `json:"project_id" jsonschema:"project id from list_projects"`
	Since      string `json:"since,omitempty" jsonschema:"optional: replay stored messages after this point first: a message id you saw (e.g. your last cursor) or an RFC 3339 time"`
	IncludeOwn *bool  `json:"include_own,omitempty" jsonschema:"optional: deliver messages sent from this account (from_me: true); default true"`
	AlertsOnly bool   `json:"alerts_only,omitempty" jsonschema:"optional: deliver only messages that match one of the owner's keywords (alert.keywords), plus history_filled/history_fill_failed events; default false"`
}

type monitorOut struct {
	MonitorID string `json:"monitor_id"`
	// Replayed is how many stored events (since) were queued ahead of live events.
	Replayed int `json:"replayed"`
	// Truncated: older events after since were not replayed (cap, or since older than the
	// retention period); fetch them with get_history before OldestReplayedID.
	Truncated        bool   `json:"truncated"`
	OldestReplayedID string `json:"oldest_replayed_id,omitempty"`
	// Cursor is where to resume if the monitor closes before a wait delivered anything.
	Cursor string `json:"cursor"`
}

type waitIn struct {
	MonitorID string `json:"monitor_id" jsonschema:"id returned by open_monitor"`
	TimeoutS  int    `json:"timeout_s,omitempty" jsonschema:"seconds to wait for new events (default 25, max 55)"`
}

type eventsOut struct {
	Events  []model.Event `json:"events"`
	Dropped int           `json:"dropped"`
	// Cursor is where to resume: pass it as open_monitor since after the monitor expired. It
	// is never empty and never moves back.
	Cursor string `json:"cursor"`
}

type monitorIn struct {
	MonitorID string `json:"monitor_id" jsonschema:"id returned by open_monitor"`
}

type okOut struct {
	OK bool `json:"ok"`
}

type historyIn struct {
	ProjectID string `json:"project_id" jsonschema:"project id the chat belongs to"`
	Chat      string `json:"chat" jsonschema:"chat: +905321234567, 905321234567, ...@s.whatsapp.net, ...@g.us or ...@lid"`
	Before    string `json:"before,omitempty" jsonschema:"only messages older than this RFC3339 time"`
	Since     string `json:"since,omitempty" jsonschema:"optional: only messages at or after this RFC3339 time"`
	Days      int    `json:"days,omitempty" jsonschema:"optional: only messages of the last N days (1-30); not together with since"`
	Limit     int    `json:"limit,omitempty" jsonschema:"max messages (default 50, max 100)"`
}

type historyOut struct {
	Events []model.Event `json:"events"`
	// More (since/days only): older messages in the range were left out; call again with
	// before = the timestamp of the first event.
	More bool `json:"more,omitempty"`
	// NoOlderStored: Pigeonhole stores nothing of this chat before Events. The chat itself may
	// go back further.
	NoOlderStored bool `json:"no_older_stored,omitempty"`
	// Hint says how to ask for older messages; only with NoOlderStored, when a fetch can help.
	Hint string `json:"hint,omitempty"`
}

type fetchHistoryIn struct {
	Chat string `json:"chat" jsonschema:"chat in one of your projects (the chat value from list_projects)"`
	Days int    `json:"days,omitempty" jsonschema:"how many days back to fetch (1-30, default 7)"`
}

type fetchHistoryOut struct {
	Chat   string `json:"chat"`
	Status string `json:"status"` // requested | already_stored
	Since  string `json:"since"`
}

type messageIn struct {
	MessageID string `json:"message_id" jsonschema:"message id from an event"`
	Chat      string `json:"chat,omitempty" jsonschema:"optional: the chat the message is in; if given it must match"`
}

type mediaIn struct {
	MessageID string `json:"message_id" jsonschema:"message id from an event"`
	Chat      string `json:"chat,omitempty" jsonschema:"optional: the chat the message is in; if given it must match"`
	Keyframe  int    `json:"keyframe,omitempty" jsonschema:"optional: 1-based keyframe of a transcribed video (see transcript.keyframes) instead of the media file"`
}

type mediaOut struct {
	Chat      string `json:"chat"`
	MessageID string `json:"message_id"`
	Kind      string `json:"kind"`
	Mime      string `json:"mime"`
	Size      int64  `json:"size"`
	Path      string `json:"path"`
}

type sendMessageIn struct {
	Chat    string `json:"chat" jsonschema:"target chat (must be in one of your projects)"`
	Text    string `json:"text" jsonschema:"message text (max 4096 chars)"`
	ReplyTo string `json:"reply_to,omitempty" jsonschema:"optional id of a message in the same chat to quote"`
}

type sentOut struct {
	Chat      string `json:"chat"`
	MessageID string `json:"message_id"`
	heldOut
}

// actOut is the result of an action on an existing message.
type actOut struct {
	OK        bool   `json:"ok"`
	Chat      string `json:"chat"`
	MessageID string `json:"message_id"`
	heldOut
}

// heldOut is set when quiet hours held the send back in the queue: it goes out at sends_at
// (re-checked then) unless the owner cancels it.
type heldOut struct {
	Queued  bool       `json:"queued,omitempty"`
	QueueID string     `json:"queue_id,omitempty"`
	SendsAt *time.Time `json:"sends_at,omitempty"`
}

type reactionIn struct {
	MessageID string `json:"message_id" jsonschema:"message to react to"`
	Chat      string `json:"chat,omitempty" jsonschema:"optional: the chat the message is in; if given it must match"`
	Emoji     string `json:"emoji" jsonschema:"emoji; empty string removes your reaction"`
}

type sendMediaIn struct {
	Chat       string `json:"chat" jsonschema:"target chat (must be in one of your projects)"`
	DataBase64 string `json:"data_base64,omitempty" jsonschema:"file content as base64 (max 16 MB); exactly one of data_base64 or path"`
	Path       string `json:"path,omitempty" jsonschema:"file path inside the Pigeonhole outbox directory; exactly one of data_base64 or path"`
	Filename   string `json:"filename,omitempty" jsonschema:"file name (helps type detection for documents)"`
	Caption    string `json:"caption,omitempty" jsonschema:"optional caption"`
	ReplyTo    string `json:"reply_to,omitempty" jsonschema:"optional id of a message in the same chat to quote"`
}

// ---------------------------------------------------------------------------
// Registration

func (s *Server) registerTools(ms *mcp.Server) {
	ro := &mcp.ToolAnnotations{ReadOnlyHint: true}
	add := func(name, desc, example string, ann *mcp.ToolAnnotations) *mcp.Tool {
		return &mcp.Tool{Name: name, Description: desc + "\nExample: " + name + " " + example, Annotations: ann}
	}
	mcp.AddTool(ms, add("hello", "Introduce this session (required first call). Returns your projects, write permission and limits.",
		`{"client":"claude-code","purpose":"answer customer questions in the Acme project"}`, ro), tool(s, "hello", s.hello))
	mcp.AddTool(ms, add("list_projects", "List your projects and their member chats. Use a member's chat value as is wherever a tool takes chat.",
		`{}`, ro), tool(s, "list_projects", s.listProjects))
	mcp.AddTool(ms, add("open_monitor", "Open a monitor on a project; then loop wait_for_messages. alerts_only=true delivers only messages matching the owner's keywords (keyword alerts extension) and history events. since replays stored messages first: those stored after a message id (e.g. your last cursor) or with a timestamp after an RFC 3339 time, capped at 400 (truncated: fill the gap with get_history). Replay covers new messages and reactions only; edits and deletions of messages from before since are not replayed (a replayed message shows its current text), nor, after an id, are older messages fetched with fetch_history. An edit or deletion id used as since resolves to the edited message's own row. include_own=false hides messages sent from this account. Returns cursor, the point to resume from.",
		`{"project_id":"prj_…","since":"3EB0…","include_own":false}`, nil), tool(s, "open_monitor", s.openMonitor))
	mcp.AddTool(ms, add("wait_for_messages", "Long-poll a monitor for new events (default 25 s, max 55 s). Returns cursor, the point to resume from; it is set even when no event came, and never moves back. Treat it as opaque. Monitors idle for 10 minutes are closed: reopen with open_monitor since=<cursor>.",
		`{"monitor_id":"mon_…","timeout_s":25}`, ro), tool(s, "wait_for_messages", s.waitForMessages))
	mcp.AddTool(ms, add("close_monitor", "Close a monitor.",
		`{"monitor_id":"mon_…"}`, nil), tool(s, "close_monitor", s.closeMonitor))
	mcp.AddTool(ms, add("get_history", "Stored message history of a chat in one of your projects, oldest first: the newest limit messages before before, optionally only those since an RFC 3339 time or of the last days (1-30). With since/days, more=true means older messages in the range were left out: call again with before = the first event's timestamp. no_older_stored=true means Pigeonhole stores nothing older of this chat; hint then says if fetch_history can ask the phone for more.",
		`{"project_id":"prj_…","chat":"+905321234567","days":7,"limit":100}`, ro), tool(s, "get_history", s.getHistory))
	mcp.AddTool(ms, add("fetch_history", "Ask the linked phone for older messages of a chat that Pigeonhole has not stored (e.g. from before the chat was added). Returns at once with status requested; the messages are stored as they arrive, not delivered one by one, and your monitors get a history_filled event (history.count) or history_fill_failed (history.reason: no_response, not_connected, send_failed) within about a minute. Then read them with get_history days=N. status already_stored: stored messages already reach that far back. The phone must be online; it decides how much it sends. Max 3 per hour; one request per chat at a time.",
		`{"chat":"+905321234567","days":7}`, nil), tool(s, "fetch_history", s.fetchHistory))
	mcp.AddTool(ms, add("get_media", "Download a message's media. Images up to 5 MB are returned inline; otherwise a local file path with metadata. keyframe returns a still image of a transcribed video instead.",
		`{"message_id":"3EB0…"}`, ro), tool(s, "get_media", s.getMedia))
	mcp.AddTool(ms, add("get_transcript", "Read the stored transcript of a voice, audio or video message (Pigeonhole transcription extension). Video transcripts have timed segments with a language per segment.",
		`{"message_id":"3EB0…"}`, ro), tool(s, "get_transcript", s.getTranscript))
	mcp.AddTool(ms, add("transcribe", "Queue transcription of an older voice, audio or video message. The result arrives on your monitor as a transcript event. Max 10 per hour.",
		`{"message_id":"3EB0…"}`, nil), tool(s, "transcribe", s.transcribe))
	mcp.AddTool(ms, add("send_message", "Send a text message (optionally as a reply). Returns the chat and the new message id. Rate limited."+quietHint,
		`{"chat":"+905321234567","text":"Hi","reply_to":"3EB0…"}`, nil), tool(s, "send_message", s.sendMessage))
	mcp.AddTool(ms, add("send_reaction", "React to a message with an emoji (empty emoji removes). chat is optional; if given it must be the message's chat. Rate limited."+quietHint,
		`{"chat":"+905321234567","message_id":"3EB0…","emoji":"👍"}`, nil), tool(s, "send_reaction", s.sendReaction))
	mcp.AddTool(ms, add("send_media", "Send an image, video, audio or document from base64 data or a file in the outbox. Returns the chat and the new message id. Rate limited."+quietHint,
		`{"chat":"120363000000000001@g.us","path":"report.pdf","caption":"Weekly report"}`, nil), tool(s, "send_media", s.sendMedia))
	mcp.AddTool(ms, add("mark_read", "Send a read receipt for a message. Only when explicitly appropriate. chat is optional; if given it must be the message's chat."+quietHint,
		`{"chat":"+905321234567","message_id":"3EB0…"}`, nil), tool(s, "mark_read", s.markRead))
}

// ---------------------------------------------------------------------------
// Read tools

func oneLine(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
}

func (s *Server) hello(c *call, in helloIn) (*mcp.CallToolResult, helloOut, error) {
	client, purpose := strings.TrimSpace(in.Client), strings.TrimSpace(in.Purpose)
	switch {
	case client == "":
		return nil, helloOut{}, failed("client is required")
	case utf8.RuneCountInString(client) > maxClient:
		return nil, helloOut{}, failed("client too long (max 100)")
	case purpose == "":
		return nil, helloOut{}, failed("purpose is required")
	case utf8.RuneCountInString(purpose) > maxPurpose:
		return nil, helloOut{}, failed("purpose too long (max 300)")
	}
	ps, _, err := s.agentProjects(c)
	if err != nil {
		return nil, helloOut{}, err
	}
	if !s.setHello(c.sid, c.agent.ID) {
		return nil, helloOut{}, denied(msgNotPermitted)
	}
	c.note("client=%s", oneLine(client))
	c.note("purpose=%s", oneLine(purpose))
	cfg := s.d.Limits()
	out := helloOut{Agent: c.agent.Name, CanWrite: c.agent.CanWrite, Projects: []projectRef{},
		Limits: limitsOut{AgentPerMinute: cfg.AgentPerMin, AgentPerHour: cfg.AgentPerHour, ChatPerHour: cfg.ChatPerHour,
			AccountPerDay: cfg.AccountPerDay, WaitDefaultS: int(monitor.DefaultWait / time.Second), WaitMaxS: int(monitor.MaxWait / time.Second)}}
	ids := make([]string, 0, len(ps))
	for _, p := range ps {
		out.Projects = append(out.Projects, projectRef{ID: p.ID, Name: p.Name})
		ids = append(ids, p.ID)
	}
	if s.d.Transcriber != nil && s.d.Transcriber.Enabled(ids) {
		out.Extensions = append(out.Extensions, "transcribe")
	}
	if s.d.Redact != nil && s.d.Redact(c.ctx).Applies(ids) {
		out.Features = append(out.Features, "masking")
		out.Notes = append(out.Notes, privacy.Note)
	}
	if s.d.Keywords != nil && s.d.Keywords.Active(ids) {
		out.Features = append(out.Features, "keyword_alerts")
		out.Notes = append(out.Notes, alerts.Note)
	}
	out.QuietHours = s.QuietState(c.ctx)
	if out.QuietHours.Enabled {
		out.Features = append(out.Features, "quiet_hours")
		out.Notes = append(out.Notes, quietNote)
	}
	return nil, out, nil
}

func (s *Server) listProjects(c *call, _ emptyIn) (*mcp.CallToolResult, listProjectsOut, error) {
	ps, _, err := s.agentProjects(c)
	if err != nil {
		return nil, listProjectsOut{}, err
	}
	out := listProjectsOut{Projects: []projectOut{}}
	for _, p := range ps {
		ms, err := s.d.Store.ListMembers(c.ctx, p.ID)
		if err != nil {
			return nil, listProjectsOut{}, err
		}
		po := projectOut{ID: p.ID, Name: p.Name, Members: []memberOut{}}
		for _, m := range ms {
			po.Members = append(po.Members, memberOut{Chat: m.JID, Kind: m.Kind, DisplayName: m.DisplayName})
		}
		out.Projects = append(out.Projects, po)
	}
	c.note("projects=%d", len(out.Projects))
	return nil, out, nil
}

// ownProject checks the (trimmed) project id is one of the agent's active projects and returns it.
func (s *Server) ownProject(c *call, projectID string) (string, error) {
	projectID = strings.TrimSpace(projectID)
	c.target = clip(projectID, maxIDLen)
	ids, err := s.agentProjectIDs(c)
	if err != nil {
		return "", err
	}
	if projectID == "" || !slices.Contains(ids, projectID) {
		return "", denied(msgNotPermitted)
	}
	return projectID, nil
}

func (s *Server) openMonitor(c *call, in openMonitorIn) (*mcp.CallToolResult, monitorOut, error) {
	pid, err := s.ownProject(c, in.ProjectID)
	if err != nil {
		return nil, monitorOut{}, err
	}
	includeOwn := in.IncludeOwn == nil || *in.IncludeOwn
	since := strings.TrimSpace(in.Since)
	var afterTS time.Time
	afterRow := int64(-1) // -1: time cursor
	out := monitorOut{}
	chats, err := s.projectChats(c.ctx, pid)
	if err != nil {
		return nil, monitorOut{}, err
	}
	switch since {
	case "":
	case cursorStart:
		afterRow = 0
	default:
		if t, perr := time.Parse(time.RFC3339Nano, since); perr == nil {
			afterTS = t
			if t.Before(s.d.Clock().Add(-s.d.Store.MessageRetention(c.ctx))) {
				out.Truncated = true // older messages may already be gone
			}
		} else {
			if len(since) > maxIDLen {
				return nil, monitorOut{}, failed(msgUnknownSince)
			}
			// An id cursor positions by storage order, so a message that arrived after the
			// cursor with an older WhatsApp timestamp is still replayed.
			afterRow, err = s.d.Store.MessageRowID(c.ctx, since, chats)
			if errors.Is(err, store.ErrNotFound) {
				return nil, monitorOut{}, failed(msgUnknownSince)
			}
			if err != nil {
				return nil, monitorOut{}, err
			}
		}
	}
	now := monitor.Position{}
	if now.ID, now.Row, err = s.d.Store.LatestStored(c.ctx, chats); err != nil {
		return nil, monitorOut{}, err
	}
	if now.ID == "" {
		now.ID = cursorStart
	}
	id := s.d.Hub.OpenWith(c.agent.ID, pid, monitor.Options{ExcludeOwn: !includeOwn, AlertsOnly: in.AlertsOnly})
	out.MonitorID = id
	c.note("monitor=%s", id)
	if !includeOwn {
		c.note("include_own=false")
	}
	if in.AlertsOnly {
		c.note("alerts_only=true")
	}
	if since != "" {
		// Opened first, then read: a message arriving meanwhile is buffered live (Prepend skips
		// its replayed copy) or, if it was stored before the read and published after it, the
		// hub drops the late live copy (replayed-key de-dup), so nothing is lost or doubled.
		var evs []model.Event
		var more bool
		if afterRow >= 0 {
			evs, more, err = s.d.Store.MessagesAfterRow(c.ctx, chats, afterRow, monitor.ReplayCap)
		} else {
			evs, more, err = s.d.Store.MessagesAfterTime(c.ctx, chats, afterTS, monitor.ReplayCap)
		}
		if err != nil {
			s.d.Hub.Close(id)
			return nil, monitorOut{}, err
		}
		inScope := evs[:0]
		for _, ev := range evs {
			if s.eventInProject(c.ctx, ev, pid) { // the same gate as live events
				if s.d.Keywords != nil {
					ev.Alert = s.d.Keywords.AlertFor(ev, pid)
				}
				inScope = append(inScope, ev)
			}
		}
		queued := s.d.Hub.Prepend(id, inScope)
		if len(queued) > 0 {
			out.OldestReplayedID = queued[0].ID
		}
		out.Replayed = len(queued)
		out.Truncated = out.Truncated || more
		c.note("replayed=%d", out.Replayed)
		c.note("truncated=%t", out.Truncated)
	}
	if out.Replayed > 0 {
		s.d.Hub.StartCursor(id, since, now)
	} else {
		s.d.Hub.StartCursor(id, "", now)
	}
	out.Cursor = s.d.Hub.Cursor(id)
	return nil, out, nil
}

// projectChats lists the project's member chats that the gate currently maps to it.
func (s *Server) projectChats(ctx context.Context, projectID string) ([]string, error) {
	ms, err := s.d.Store.ListMembers(ctx, projectID)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, m := range ms {
		j, err := types.ParseJID(m.JID)
		if err != nil {
			continue
		}
		if cj, ok := s.d.Gate.Canonical(ctx, j); ok && slices.Contains(s.d.Gate.Projects(ctx, cj), projectID) {
			out = append(out, cj.String())
		}
	}
	return out, nil
}

// ownMonitor returns the agent's monitor info; another agent's monitor looks absent.
func (s *Server) ownMonitor(c *call, id string) (monitor.Info, error) {
	id = strings.TrimSpace(id)
	c.target = clip(id, maxIDLen)
	for _, m := range s.d.Hub.Active() {
		if m.ID == id && m.AgentID == c.agent.ID {
			return m, nil
		}
	}
	if t, ok := s.d.Hub.Closed(c.agent.ID, id); ok && t.Reason == monitor.ReasonAccessRemoved {
		return monitor.Info{}, denied(s.msgAccessRemoved(c, t.ProjectID))
	}
	return monitor.Info{}, denied(msgMonNotFound)
}

// refreshAgent re-reads the agent and replaces c.agent with the current DB state (grants,
// write flag). A revoked or deleted agent loses its monitors and hello state. It looks the
// agent up by id, not by the request's token: an OAuth access token may expire during a long
// call without the agent losing access (the client refreshes before its next request), while
// revocation always marks the agent row.
func (s *Server) refreshAgent(c *call) error {
	ag, err := s.d.Store.AgentByID(c.ctx, c.agent.ID)
	if errors.Is(err, store.ErrRevoked) || errors.Is(err, store.ErrNotFound) {
		s.d.Hub.CloseAgent(c.agent.ID)
		s.forgetAgent(c.agent.ID)
		return denied("agent revoked")
	}
	if err != nil {
		return err
	}
	c.agent = ag
	return nil
}

const msgAccessRevoked = "monitor closed: access revoked"

// msgAccessRemoved tells the agent the owner took the monitor's project away, so it does not
// try to reopen the monitor (msgMonNotFound would suggest that).
func (s *Server) msgAccessRemoved(c *call, projectID string) string {
	proj := projectID
	if ps, err := s.d.Store.ListProjects(c.ctx, true); err == nil {
		for _, p := range ps {
			if p.ID == projectID {
				proj = fmt.Sprintf("%q (%s)", p.Name, p.ID)
				break
			}
		}
	}
	return "This monitor was closed because the owner removed this agent's access to project " + proj + ". Do not reopen it."
}

// monitorStillGranted re-reads the agent and its active projects; if the monitor's project
// is no longer granted (or no longer active) the monitor is closed.
func (s *Server) monitorStillGranted(c *call, info monitor.Info) error {
	if err := s.refreshAgent(c); err != nil {
		return err
	}
	if !slices.Contains(c.agent.ProjectIDs, info.ProjectID) { // the grant itself was removed
		s.d.Hub.CloseFor(info.ID, monitor.ReasonAccessRemoved)
		return denied(s.msgAccessRemoved(c, info.ProjectID))
	}
	ids, err := s.agentProjectIDs(c)
	if err != nil {
		return err
	}
	if !slices.Contains(ids, info.ProjectID) {
		s.d.Hub.Close(info.ID)
		return denied(msgAccessRevoked)
	}
	return nil
}

func (s *Server) waitForMessages(c *call, in waitIn) (*mcp.CallToolResult, eventsOut, error) {
	info, err := s.ownMonitor(c, in.MonitorID)
	if err != nil {
		return nil, eventsOut{}, err
	}
	if err := s.monitorStillGranted(c, info); err != nil {
		return nil, eventsOut{}, err
	}
	timeout := monitor.DefaultWait
	if in.TimeoutS > 0 {
		timeout = time.Duration(in.TimeoutS) * time.Second
	}
	timeout = min(timeout, monitor.MaxWait)
	deadline := time.Now().Add(timeout)
	for {
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return nil, eventsOut{Events: []model.Event{}, Cursor: s.d.Hub.Cursor(info.ID)}, nil
		}
		if s.readsBlocked() { // paused while this wait was pending
			return nil, eventsOut{}, denied(msgAccessPaused)
		}
		b, err := s.d.Hub.Wait(c.ctx, c.agent.ID, info.ID, min(remaining, s.d.RevokePoll))
		switch {
		case errors.Is(err, monitor.ErrNotFound):
			// Closed between two slices: report revocation if that is why.
			if gerr := s.monitorStillGranted(c, info); gerr != nil {
				return nil, eventsOut{}, gerr
			}
			return nil, eventsOut{}, denied(msgMonNotFound)
		case errors.Is(err, monitor.ErrClosed):
			// Closed concurrently: report revocation if that is why.
			if gerr := s.monitorStillGranted(c, info); gerr != nil {
				return nil, eventsOut{}, gerr
			}
			return nil, eventsOut{}, failed("monitor closed")
		case errors.Is(err, monitor.ErrBusy):
			return nil, eventsOut{}, failed("monitor already has a pending wait")
		case err != nil:
			return nil, eventsOut{}, failed("wait cancelled")
		}
		// Re-check grants every slice, and once more before handing out any events.
		if err := s.monitorStillGranted(c, info); err != nil {
			return nil, eventsOut{}, err
		}
		if s.readsBlocked() { // events taken meanwhile stay in the store (get_history)
			return nil, eventsOut{}, denied(msgAccessPaused)
		}
		if len(b.Events) > 0 || b.Dropped > 0 {
			out := eventsOut{Events: []model.Event{}, Dropped: b.Dropped}
			mk := s.newMasker(c)
			for _, ev := range b.Events {
				if s.eventInProject(c.ctx, ev, info.ProjectID) {
					out.Events = append(out.Events, mk.event(ev))
				}
			}
			// By storage position, not the last event: an edit, a deletion or a transcript has
			// the id of an earlier message, and history_filled has none.
			var last monitor.Position
			if last.ID, last.Row, err = s.d.Store.LatestStoredOf(c.ctx, out.Events); err != nil {
				// The events are already taken from the monitor: hand them over. The cursor
				// stays behind, so a resume repeats them rather than losing any.
				s.d.Log.Error().Err(err).Msg("mcp: cursor position")
			} else {
				s.d.Hub.Advance(info.ID, last)
			}
			out.Cursor = s.d.Hub.Cursor(info.ID)
			c.note("events=%d", len(out.Events))
			c.note("dropped=%d", out.Dropped)
			mk.note(c)
			return nil, out, nil
		}
	}
}

// eventInProject is defense in depth: the event's chat must still be in the monitor's project.
func (s *Server) eventInProject(ctx context.Context, ev model.Event, projectID string) bool {
	j, err := types.ParseJID(ev.Chat)
	if err != nil {
		return false
	}
	return slices.Contains(s.d.Gate.Projects(ctx, j), projectID)
}

func (s *Server) closeMonitor(c *call, in monitorIn) (*mcp.CallToolResult, okOut, error) {
	info, err := s.ownMonitor(c, in.MonitorID)
	if err != nil {
		return nil, okOut{}, err
	}
	s.d.Hub.Close(info.ID)
	return nil, okOut{OK: true}, nil
}

func (s *Server) getHistory(c *call, in historyIn) (*mcp.CallToolResult, historyOut, error) {
	pid, err := s.ownProject(c, in.ProjectID)
	if err != nil {
		return nil, historyOut{}, err
	}
	chat, err := s.parseChat(c.ctx, in.Chat)
	if err != nil {
		return nil, historyOut{}, err
	}
	c.target = chat.String()
	if !slices.Contains(s.d.Gate.Projects(c.ctx, chat), pid) {
		return nil, historyOut{}, denied(msgNotPermitted)
	}
	var before time.Time
	if b := strings.TrimSpace(in.Before); b != "" {
		before, err = time.Parse(time.RFC3339, b)
		if err != nil {
			return nil, historyOut{}, failed("invalid before (want RFC3339)")
		}
	}
	since, err := historySince(in.Since, in.Days, s.d.Clock())
	if err != nil {
		return nil, historyOut{}, err
	}
	limit := in.Limit
	if limit <= 0 {
		limit = historyDefault
	}
	limit = min(limit, historyMax)
	out := historyOut{}
	var evs []model.Event
	if since.IsZero() {
		evs, err = s.d.Store.History(c.ctx, chat.String(), before, limit)
	} else {
		evs, err = s.d.Store.HistoryRange(c.ctx, chat.String(), since, before, limit+1)
		if len(evs) > limit {
			evs, out.More = evs[1:], true // the oldest extra row only tells there is more
		}
		c.note("since=%s", since.UTC().Format(time.RFC3339))
	}
	if err != nil {
		return nil, historyOut{}, err
	}
	if evs == nil {
		evs = []model.Event{}
	}
	if !out.More {
		if err := s.noteStoredEnd(c, chat.String(), since, evs, &out); err != nil {
			return nil, historyOut{}, err
		}
	}
	mk := s.newMasker(c)
	for i := range evs {
		evs[i] = mk.event(evs[i])
	}
	c.note("project=%s", pid)
	c.note("count=%d", len(evs))
	mk.note(c)
	out.Events = evs
	return nil, out, nil
}

// noteStoredEnd sets NoOlderStored when evs reach the start of what is stored for chat, and
// Hint when fetch_history can ask the phone for more. A range (since) that the stored messages
// cover completely is not marked.
func (s *Server) noteStoredEnd(c *call, chat string, since time.Time, evs []model.Event, out *historyOut) error {
	oldest, ok, err := s.d.Store.OldestMessage(c.ctx, chat)
	if err != nil {
		return err
	}
	if ok {
		if !since.IsZero() && !oldest.TS.After(since) {
			return nil
		}
		if len(evs) > 0 && evs[0].ID != oldest.ID {
			return nil // more is stored before the first event
		}
	}
	out.NoOlderStored = true
	reach := min(maxDays*24*time.Hour, s.d.Store.MessageRetention(c.ctx))
	if s.d.History != nil && (!ok || oldest.TS.After(s.d.Clock().Add(-reach))) {
		out.Hint = msgHistoryHint
	}
	return nil
}

// historySince turns get_history's since or days into a lower time bound (zero = none).
func historySince(since string, days int, now time.Time) (time.Time, error) {
	since = strings.TrimSpace(since)
	switch {
	case since != "" && days != 0:
		return time.Time{}, failed("give since or days, not both")
	case days != 0:
		if days < 1 || days > maxDays {
			return time.Time{}, failed("days must be 1-30")
		}
		return now.Add(-time.Duration(days) * 24 * time.Hour), nil
	case since != "":
		t, err := time.Parse(time.RFC3339, since)
		if err != nil {
			return time.Time{}, failed("invalid since (want RFC3339)")
		}
		return t, nil
	}
	return time.Time{}, nil
}

// insideDir reports whether p is inside dir (symlinks resolved).
func insideDir(dir, p string) bool {
	if dir == "" {
		return false
	}
	rd, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return false
	}
	rp, err := filepath.EvalSymlinks(p)
	if err != nil {
		return false
	}
	rel, err := filepath.Rel(rd, rp)
	return err == nil && rel != "." && !strings.HasPrefix(rel, "..") && !filepath.IsAbs(rel)
}

func (s *Server) getMedia(c *call, in mediaIn) (*mcp.CallToolResult, mediaOut, error) {
	c.target = clip(strings.TrimSpace(in.MessageID), maxIDLen)
	ids, err := s.agentProjectIDs(c)
	if err != nil {
		return nil, mediaOut{}, err
	}
	want, err := s.messageChat(c, ids, in.Chat)
	if err != nil {
		return nil, mediaOut{}, err
	}
	ev, chat, err := s.resolveMessage(c, ids, in.MessageID, want, msgNotInChat)
	if err != nil {
		return nil, mediaOut{}, err
	}
	c.target = chat.String()
	c.note("message=%s", ev.ID)
	if ev.Media == nil || ev.Revoked || ev.Media.Kind == "" {
		return nil, mediaOut{}, failed("message has no media")
	}
	if in.Keyframe != 0 {
		return s.keyframe(c, ev, chat, in.Keyframe)
	}
	path := ev.Media.Path
	if path == "" {
		if s.d.Media == nil {
			return nil, mediaOut{}, failed("media download unavailable")
		}
		path, err = s.d.Media.DownloadMedia(c.ctx, ev, s.d.MediaDir)
		if err != nil {
			s.d.Log.Warn().Err(err).Str("message", ev.ID).Msg("mcp: media download failed")
			return nil, mediaOut{}, failed("media download failed")
		}
	}
	if !insideDir(s.d.MediaDir, path) {
		return nil, mediaOut{}, failed("media unavailable")
	}
	st, err := os.Stat(path)
	if err != nil || !st.Mode().IsRegular() {
		return nil, mediaOut{}, failed("media unavailable")
	}
	out := mediaOut{Chat: chat.String(), MessageID: ev.ID, Kind: ev.Media.Kind, Mime: ev.Media.Mime, Size: st.Size(), Path: path}
	c.note("kind=%s", out.Kind)
	c.note("size=%d", out.Size)
	if strings.HasPrefix(out.Mime, "image/") && out.Size <= maxInlineImage {
		data, err := os.ReadFile(path) // path comes from our own store/downloader, inside MediaDir
		if err != nil {
			return nil, mediaOut{}, failed("media unavailable")
		}
		meta, _ := json.Marshal(out)
		res := &mcp.CallToolResult{Content: []mcp.Content{
			&mcp.ImageContent{Data: data, MIMEType: out.Mime},
			&mcp.TextContent{Text: string(meta)},
		}}
		c.note("inline=true")
		return res, out, nil
	}
	return nil, out, nil
}

// ---------------------------------------------------------------------------
// Write tools

func sendErr(err error) error {
	switch {
	case errors.Is(err, wa.ErrNotConnected):
		return failed("whatsapp not connected")
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return failed("cancelled")
	default:
		return failedf("send failed")
	}
}

func (s *Server) requireWrite(c *call) error {
	if !c.agent.CanWrite {
		return denied(msgReadOnly)
	}
	return nil
}

// writeTarget resolves chat and checks the agent may send there.
func (s *Server) writeTarget(c *call, agentProjects []string, raw string) (types.JID, error) {
	chat, err := s.parseChat(c.ctx, raw)
	if err != nil {
		return types.JID{}, err
	}
	c.target = chat.String()
	if !s.d.Gate.CanSend(agentProjects, chat) {
		return types.JID{}, denied(msgNotPermitted)
	}
	return chat, nil
}

// replyTarget resolves reply_to: it must be visible to the agent and in the same chat.
func (s *Server) replyTarget(c *call, agentProjects []string, id string, chat types.JID) (*model.Event, error) {
	if strings.TrimSpace(id) == "" {
		return nil, nil
	}
	ev, _, err := s.resolveMessage(c, agentProjects, id, chat, msgReplyOtherChat)
	if err != nil {
		return nil, err
	}
	c.note("reply_to=%s", ev.ID)
	return &ev, nil
}

func (s *Server) allow(c *call, chat types.JID) error {
	err := s.d.Limiter.Allow(c.agent.ID, chat.String())
	var rl *limits.ErrRateLimited
	switch {
	case err == nil:
		return nil
	case errors.Is(err, limits.ErrKillSwitch):
		return denied(msgKillSwitch)
	case errors.As(err, &rl):
		secs := int(math.Ceil(rl.RetryAfter.Seconds()))
		if secs < 1 {
			secs = 1
		}
		return &toolErr{msg: fmt.Sprintf("rate limited (%s), retry after %ds", rl.Scope, secs), denied: true, retry: true}
	default:
		return err
	}
}

// recheckWrite re-validates everything right before the Sender call (state may have changed
// during the jitter): kill switch, token, write flag, current grants for chat and target.
func (s *Server) recheckWrite(c *call, chat types.JID, target *model.Event) error {
	if s.d.Limiter.Killed() {
		return denied(msgKillSwitch)
	}
	if err := s.quietClosed(c); err != nil {
		return err
	}
	if err := s.refreshAgent(c); err != nil {
		return err
	}
	if !c.agent.CanWrite {
		return denied(msgReadOnly)
	}
	ids, err := s.agentProjectIDs(c)
	if err != nil {
		return err
	}
	if !s.d.Gate.CanSend(ids, chat) {
		return denied(msgNotPermitted)
	}
	if target != nil {
		if _, _, err := s.resolveMessage(c, ids, target.ID, chat, msgReplyOtherChat); err != nil {
			return err
		}
	}
	return nil
}

// auditAttempt writes a "send_attempt" row before any outbound action. If the audit log
// cannot be written the action is refused (fail closed).
func (s *Server) auditAttempt(c *call, tool string, chat types.JID) error {
	err := s.d.Store.Audit(context.WithoutCancel(c.ctx), store.Entry{Actor: c.agent.Name, Action: "send_attempt",
		Target: chat.String(), Result: "attempt", Detail: "tool=" + tool})
	if err != nil {
		s.d.Log.Error().Err(err).Msg("mcp: audit unavailable, refusing send")
		return failed("audit unavailable")
	}
	if h := s.afterAttempt.Load(); h != nil {
		(*h)()
	}
	return nil
}

// finalChecks runs immediately before an outbound Sender call, after the (possibly slow)
// audit write: full re-validation, then the kill switch as the very last in-memory check.
func (s *Server) finalChecks(c *call, tool string, chat types.JID, target *model.Event) error {
	if err := s.auditAttempt(c, tool, chat); err != nil {
		return err
	}
	if err := s.recheckWrite(c, chat, target); err != nil {
		return err
	}
	if s.d.Limiter.Killed() {
		return denied(msgKillSwitch)
	}
	return nil
}

// paced runs send after the limiter admits it, with jitter and (optionally) a typing indicator.
// target (reply_to or reaction target) is re-validated after the jitter together with chat.
func (s *Server) paced(c *call, tool string, chat types.JID, target *model.Event, typing bool, send func() error) error {
	if err := s.allow(c, chat); err != nil {
		return err
	}
	if s.d.AfterSend != nil {
		defer s.d.AfterSend()
	}
	if typing {
		if err := s.d.Sender.Typing(c.ctx, chat, true); err != nil {
			s.d.Log.Debug().Err(err).Msg("mcp: typing on failed")
		}
		defer func() {
			if err := s.d.Sender.Typing(context.WithoutCancel(c.ctx), chat, false); err != nil {
				s.d.Log.Debug().Err(err).Msg("mcp: typing off failed")
			}
		}()
	}
	if err := s.d.Sleep(c.ctx, s.d.Limiter.Jitter()); err != nil {
		return failed("cancelled")
	}
	if err := s.finalChecks(c, tool, chat, target); err != nil {
		return err
	}
	return send()
}

func (s *Server) sendMessage(c *call, in sendMessageIn) (*mcp.CallToolResult, sentOut, error) {
	if err := s.requireWrite(c); err != nil {
		return nil, sentOut{}, err
	}
	ids, err := s.agentProjectIDs(c)
	if err != nil {
		return nil, sentOut{}, err
	}
	chat, err := s.writeTarget(c, ids, in.Chat)
	if err != nil {
		return nil, sentOut{}, err
	}
	reply, err := s.replyTarget(c, ids, in.ReplyTo, chat)
	if err != nil {
		return nil, sentOut{}, err
	}
	n := utf8.RuneCountInString(in.Text)
	c.note("len=%d", n)
	if strings.TrimSpace(in.Text) == "" {
		return nil, sentOut{}, failed("text is required")
	}
	if n > maxText {
		return nil, sentOut{}, failed("text too long (max 4096)")
	}
	if q, err := s.holdForQuiet(c, "send_message", chat, queuedPayload{Text: in.Text, ReplyTo: eventID(reply)}); q != nil || err != nil {
		return nil, sentOut{Chat: chat.String(), heldOut: q.out()}, err
	}
	id, err := s.deliverText(c, chat, in.Text, reply)
	if err != nil {
		return nil, sentOut{}, err
	}
	c.note("sent=%s", id)
	return nil, sentOut{Chat: chat.String(), MessageID: id}, nil
}

func (s *Server) deliverText(c *call, chat types.JID, text string, reply *model.Event) (string, error) {
	var id string
	err := s.paced(c, "send_message", chat, reply, true, func() error {
		var err error
		id, err = s.d.Sender.SendText(c.ctx, chat, text, reply)
		if err != nil {
			return sendErr(err)
		}
		return nil
	})
	return id, err
}

// validEmoji accepts "" (remove) or a short non-ASCII-letter sequence.
func validEmoji(e string) bool {
	if e == "" {
		return true
	}
	if !utf8.ValidString(e) || utf8.RuneCountInString(e) > 10 || len(e) > 40 {
		return false
	}
	for _, r := range e {
		if r < 0x80 && (unicode.IsLetter(r) || unicode.IsSpace(r) || unicode.IsPunct(r) && r != '#' && r != '*') {
			return false
		}
	}
	return true
}

func (s *Server) sendReaction(c *call, in reactionIn) (*mcp.CallToolResult, actOut, error) {
	c.target = clip(strings.TrimSpace(in.MessageID), maxIDLen)
	if err := s.requireWrite(c); err != nil {
		return nil, actOut{}, err
	}
	ids, err := s.agentProjectIDs(c)
	if err != nil {
		return nil, actOut{}, err
	}
	want, err := s.messageChat(c, ids, in.Chat)
	if err != nil {
		return nil, actOut{}, err
	}
	ev, chat, err := s.resolveMessage(c, ids, in.MessageID, want, msgNotInChat)
	if err != nil {
		return nil, actOut{}, err
	}
	c.target = chat.String()
	c.note("message=%s", ev.ID)
	if !s.d.Gate.CanSend(ids, chat) {
		return nil, actOut{}, denied(msgNotPermitted)
	}
	if !validEmoji(in.Emoji) {
		return nil, actOut{}, failed("invalid emoji")
	}
	c.note("remove=%t", in.Emoji == "")
	if q, err := s.holdForQuiet(c, "send_reaction", chat, queuedPayload{MessageID: ev.ID, Emoji: in.Emoji}); q != nil || err != nil {
		return nil, actOut{OK: q != nil, Chat: chat.String(), MessageID: ev.ID, heldOut: q.out()}, err
	}
	if err := s.deliverReaction(c, chat, ev, in.Emoji); err != nil {
		return nil, actOut{}, err
	}
	return nil, actOut{OK: true, Chat: chat.String(), MessageID: ev.ID}, nil
}

func (s *Server) deliverReaction(c *call, chat types.JID, ev model.Event, emoji string) error {
	return s.paced(c, "send_reaction", chat, &ev, false, func() error {
		if err := s.d.Sender.SendReaction(c.ctx, ev, emoji); err != nil {
			return sendErr(err)
		}
		return nil
	})
}

func mediaErr(err error) error {
	switch {
	case errors.Is(err, media.ErrOutsideOutbox), errors.Is(err, media.ErrHardLink):
		return denied("path not permitted (must be a file inside the outbox)")
	case errors.Is(err, media.ErrNotFound):
		return failed("file not found")
	case errors.Is(err, media.ErrNotRegular):
		return failed("not a regular file")
	case errors.Is(err, media.ErrTooLarge):
		return failed("file too large (max 16 MB)")
	default:
		return failed("invalid media data")
	}
}

func (s *Server) loadMedia(in sendMediaIn) ([]byte, string, error) {
	hasData, hasPath := in.DataBase64 != "", strings.TrimSpace(in.Path) != ""
	if hasData == hasPath {
		return nil, "", failed("provide exactly one of data_base64 or path")
	}
	if hasData {
		data, err := media.DecodeInline(in.DataBase64)
		if err != nil {
			return nil, "", mediaErr(err)
		}
		return data, "inline", nil
	}
	if s.d.OutboxDir == "" {
		return nil, "", denied("path not permitted (must be a file inside the outbox)")
	}
	f, size, err := media.Open(s.d.OutboxDir, in.Path)
	if err != nil {
		return nil, "", mediaErr(err)
	}
	defer f.Close()
	data, err := media.ReadAll(f, size)
	if err != nil {
		return nil, "", mediaErr(err)
	}
	return data, "outbox", nil
}

func (s *Server) sendMedia(c *call, in sendMediaIn) (*mcp.CallToolResult, sentOut, error) {
	if err := s.requireWrite(c); err != nil {
		return nil, sentOut{}, err
	}
	ids, err := s.agentProjectIDs(c)
	if err != nil {
		return nil, sentOut{}, err
	}
	chat, err := s.writeTarget(c, ids, in.Chat)
	if err != nil {
		return nil, sentOut{}, err
	}
	reply, err := s.replyTarget(c, ids, in.ReplyTo, chat)
	if err != nil {
		return nil, sentOut{}, err
	}
	if utf8.RuneCountInString(in.Caption) > maxCaption {
		return nil, sentOut{}, failed("caption too long (max 4096)")
	}
	if len(in.Filename) > maxFilename {
		return nil, sentOut{}, failed("filename too long")
	}
	data, source, err := s.loadMedia(in)
	if err != nil {
		return nil, sentOut{}, err
	}
	name := in.Filename
	if name == "" && source == "outbox" {
		name = filepath.Base(in.Path)
	}
	kind, mimeType := media.Detect(data, name)
	c.note("source=%s", source)
	c.note("kind=%s", kind)
	c.note("size=%d", len(data))
	c.note("caption_len=%d", utf8.RuneCountInString(in.Caption))
	p := queuedPayload{Data: data, Kind: kind, Mime: mimeType, Caption: in.Caption, ReplyTo: eventID(reply)}
	if q, err := s.holdForQuiet(c, "send_media", chat, p); q != nil || err != nil {
		return nil, sentOut{Chat: chat.String(), heldOut: q.out()}, err
	}
	id, err := s.deliverMedia(c, chat, p, reply)
	if err != nil {
		return nil, sentOut{}, err
	}
	c.note("sent=%s", id)
	return nil, sentOut{Chat: chat.String(), MessageID: id}, nil
}

func (s *Server) deliverMedia(c *call, chat types.JID, p queuedPayload, reply *model.Event) (string, error) {
	var id string
	err := s.paced(c, "send_media", chat, reply, true, func() error {
		var err error
		id, err = s.d.Sender.SendMedia(c.ctx, chat, p.Data, p.Kind, p.Mime, p.Caption, reply)
		if err != nil {
			return sendErr(err)
		}
		return nil
	})
	return id, err
}

func (s *Server) markRead(c *call, in messageIn) (*mcp.CallToolResult, actOut, error) {
	c.target = clip(strings.TrimSpace(in.MessageID), maxIDLen)
	if err := s.requireWrite(c); err != nil {
		return nil, actOut{}, err
	}
	ids, err := s.agentProjectIDs(c)
	if err != nil {
		return nil, actOut{}, err
	}
	want, err := s.messageChat(c, ids, in.Chat)
	if err != nil {
		return nil, actOut{}, err
	}
	ev, chat, err := s.resolveMessage(c, ids, in.MessageID, want, msgNotInChat)
	if err != nil {
		return nil, actOut{}, err
	}
	c.target = chat.String()
	c.note("message=%s", ev.ID)
	if !s.d.Gate.CanSend(ids, chat) {
		return nil, actOut{}, denied(msgNotPermitted)
	}
	// Read receipts are not rate limited, but the kill switch stops every outbound action.
	if s.d.Limiter.Killed() {
		return nil, actOut{}, denied(msgKillSwitch)
	}
	if q, err := s.holdForQuiet(c, "mark_read", chat, queuedPayload{MessageID: ev.ID}); q != nil || err != nil {
		return nil, actOut{OK: q != nil, Chat: chat.String(), MessageID: ev.ID, heldOut: q.out()}, err
	}
	if err := s.deliverRead(c, chat, ev); err != nil {
		return nil, actOut{}, err
	}
	return nil, actOut{OK: true, Chat: chat.String(), MessageID: ev.ID}, nil
}

func (s *Server) deliverRead(c *call, chat types.JID, ev model.Event) error {
	if err := s.finalChecks(c, "mark_read", chat, &ev); err != nil {
		return err
	}
	if err := s.d.Sender.MarkRead(c.ctx, ev); err != nil {
		return sendErr(err)
	}
	return nil
}
