package control

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"sync"
	"sync/atomic"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// TokenFunc returns the bearer token for the next request (it may refresh it).
type TokenFunc func(ctx context.Context) (string, error)

// Target is where and as whom a bridge connects.
type Target struct {
	Endpoint string
	Token    TokenFunc
}

var (
	// ErrAccess: Pigeonhole does not accept this connection (denied or revoked). Final.
	ErrAccess = errors.New("Pigeonhole no longer accepts this connection")
	// ErrApprovalExpired: the owner did not answer in time. The next tool call asks again.
	ErrApprovalExpired = errors.New("the approval request expired")

	errUnavailable = errors.New("Pigeonhole is not reachable. Make sure the Pigeonhole app is running, then try again")
	errInterrupted = errors.New("the connection to Pigeonhole was interrupted while this call was running, so it may or may not have taken effect. Check before you repeat it")
)

const (
	defaultReconnectWait = 15 * time.Second
	reconnectPauseMin    = 100 * time.Millisecond
	reconnectPauseMax    = 2 * time.Second
	approvalPauseMax     = 30 * time.Second
	// maxSends caps how often one call is offered to a new session.
	maxSends = 3
)

// BridgeConfig configures RunBridge.
type BridgeConfig struct {
	// Local is the client's side (stdio).
	Local mcp.Transport
	// Dial finds the running Pigeonhole and a token for it. again is true when the bridge was
	// connected before: the owner must then not be asked for approval. An error that wraps
	// ErrAccess is final.
	Dial func(ctx context.Context, again bool) (Target, error)
	// Approval, if set, makes the bridge answer the client while the first Dial waits for the
	// owner, instead of leaving it without any answer.
	Approval *Approval
	// ReconnectWait is how long a call waits for a restarting Pigeonhole (0 = 15 s).
	ReconnectWait time.Duration
}

// Approval is a connection that waits for the owner.
type Approval struct {
	// Server answers in place of Pigeonhole: same tools, but every call returns Message.
	Server *mcp.Server

	once    sync.Once
	pending chan struct{} // closed by the first Pending
	retry   chan struct{}

	mu      sync.Mutex
	code    string
	expired bool
}

func (a *Approval) init() {
	a.once.Do(func() { a.pending, a.retry = make(chan struct{}), make(chan struct{}, 1) })
}

// Pending tells the bridge that the owner is being asked, with the code Pigeonhole shows.
func (a *Approval) Pending(code string) {
	a.init()
	a.mu.Lock()
	defer a.mu.Unlock()
	a.code, a.expired = code, false
	select {
	case <-a.pending:
	default:
		close(a.pending)
	}
}

// Message is the answer to a tool call made before the approval. After an expired request it
// also makes the bridge ask the owner again.
func (a *Approval) Message() string {
	a.init()
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.expired {
		select {
		case a.retry <- struct{}{}:
		default:
		}
		return "The approval request in Pigeonhole expired without an answer, so a new one is being opened. " +
			"Ask the user to open Pigeonhole (menu bar icon or main window) and approve the connection, then call this tool again."
	}
	return "This connection is waiting for approval in Pigeonhole (code " + a.code + "). " +
		"Ask the user to open Pigeonhole (menu bar icon or main window), review the request with this code and approve it, then call this tool again."
}

func (a *Approval) expire() {
	a.mu.Lock()
	a.expired = true
	a.mu.Unlock()
}

// bridgeRT adds the agent's bearer token and, once known, the negotiated MCP protocol version
// to every request (the raw client connection is not told about the initialize result). It
// remembers a refusal, which the SDK reports as plain text only.
type bridgeRT struct {
	token   TokenFunc
	base    http.RoundTripper
	refused atomic.Bool
	version atomic.Value // string
}

func (b *bridgeRT) RoundTrip(r *http.Request) (*http.Response, error) {
	tok, err := b.token(r.Context())
	if err != nil {
		return nil, &notSentError{fmt.Errorf("no token: %w", err)}
	}
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+tok)
	if v, _ := b.version.Load().(string); v != "" && r.Header.Get("Mcp-Protocol-Version") == "" {
		r.Header.Set("Mcp-Protocol-Version", v)
	}
	resp, err := b.base.RoundTrip(r)
	if err == nil && resp.StatusCode == http.StatusUnauthorized {
		b.refused.Store(true)
	}
	return resp, err
}

// notSentError is a request that never left the bridge.
type notSentError struct{ error }

func (e *notSentError) Unwrap() error { return e.error }

// notSent reports whether a failed write certainly did not run on the server, so that it may
// be sent again: Pigeonhole was not listening, or it does not know the session (it restarted,
// or the session was idle for too long).
func notSent(err error) bool {
	var ns *notSentError
	var op *net.OpError
	return errors.Is(err, mcp.ErrSessionMissing) || errors.As(err, &ns) || (errors.As(err, &op) && op.Op == "dial")
}

// session is one connection of the bridge: to Pigeonhole, or to the Approval server.
type session struct {
	conn mcp.Connection
	rt   *bridgeRT // nil for the Approval server

	mu          sync.Mutex
	closed      bool
	initialized bool
	calls       map[jsonrpc.ID]*sentCall
	internal    map[jsonrpc.ID]chan *jsonrpc.Response
}

type sentCall struct {
	req       *jsonrpc.Request
	delivered bool // the server took it: if the session ends now, its outcome is unknown
}

func (s *session) add(req *jsonrpc.Request) {
	s.mu.Lock()
	s.calls[req.ID] = &sentCall{req: req}
	s.mu.Unlock()
}

// take removes and returns the call with this id; nil if it was already answered.
func (s *session) take(id jsonrpc.ID) *jsonrpc.Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.calls[id]
	if c == nil {
		return nil
	}
	delete(s.calls, id)
	return c.req
}

// delivered notes that the server accepted a call. False if the session ended meanwhile and
// the call will get no answer.
func (s *session) delivered(id jsonrpc.ID) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.calls[id]
	if c == nil {
		return true
	}
	if s.closed {
		delete(s.calls, id)
		return false
	}
	c.delivered = true
	return true
}

// end closes the session once and returns the delivered calls that are still unanswered.
func (s *session) end() []*jsonrpc.Request {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	var open []*jsonrpc.Request
	for id, c := range s.calls {
		if c.delivered {
			open = append(open, c.req)
			delete(s.calls, id)
		}
	}
	for id, ch := range s.internal {
		close(ch)
		delete(s.internal, id)
	}
	s.mu.Unlock()
	// Close sends a DELETE that may have to time out: nobody waits for it.
	go s.conn.Close()
	return open
}

type bridge struct {
	c     BridgeConfig
	ctx   context.Context
	local mcp.Connection
	fatal chan error

	// setup is held while a session is set up and while an initialize is on its way, so that
	// every session gets the handshake exactly once.
	setup chan struct{}
	first chan dialed // the Dial that waits for the owner
	seq   atomic.Int64

	mu        sync.Mutex
	cur       *session // nil: lost, the next call reconnects
	init      *jsonrpc.Request
	hello     json.RawMessage // params of the last successful hello call
	cancelled map[jsonrpc.ID]bool
	open      map[jsonrpc.ID]bool // calls being forwarded
}

// Bridge pumps JSON-RPC messages between a local transport (stdio for `pigeonholed mcp-stdio`)
// and the Pigeonhole MCP server at a fixed endpoint. See RunBridge.
func Bridge(ctx context.Context, local mcp.Transport, endpoint, token string) error {
	return RunBridge(ctx, BridgeConfig{Local: local, Dial: func(context.Context, bool) (Target, error) {
		return Target{Endpoint: endpoint, Token: func(context.Context) (string, error) { return token, nil }}, nil
	}})
}

// RunBridge pumps JSON-RPC messages between the local side and Pigeonhole's streamable HTTP
// endpoint. It returns nil when the local side closes (EOF) and an error when Pigeonhole
// refuses the connection.
//
// MCP sessions live in Pigeonhole's memory, but clients such as Claude Desktop keep one bridge
// for days and do not start it again. So when the session is gone, the next call opens a new
// one: the bridge repeats the client's initialize and hello, and then sends the call. A call
// is repeated only if it cannot have run; one that was cut off is answered with an error.
func RunBridge(ctx context.Context, c BridgeConfig) error {
	if c.ReconnectWait <= 0 {
		c.ReconnectWait = defaultReconnectWait
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	b := &bridge{c: c, ctx: ctx, fatal: make(chan error, 1), setup: make(chan struct{}, 1),
		cancelled: map[jsonrpc.ID]bool{}, open: map[jsonrpc.ID]bool{}}

	if err := b.start(); err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return err
	}
	defer func() {
		if s := b.current(); s != nil {
			_ = s.conn.Close() // ends the session in Pigeonhole
		}
	}()
	// The client's messages wait in the pipe until here.
	var err error
	if b.local, err = c.Local.Connect(ctx); err != nil {
		return err
	}
	defer b.local.Close()
	go b.pump(b.current())
	if b.first != nil {
		go b.awaitApproval()
	}
	done := make(chan error, 1)
	go func() { done <- b.readLocal() }()
	select {
	case err = <-done:
	case err = <-b.fatal:
	}
	if ctx.Err() != nil || errors.Is(err, context.Canceled) {
		return nil
	}
	return err
}

func (b *bridge) fail(err error) {
	select {
	case b.fatal <- err:
	default:
	}
}

func (b *bridge) current() *session {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.cur
}

func (b *bridge) setCurrent(s *session) {
	b.mu.Lock()
	b.cur = s
	b.mu.Unlock()
}

// lock takes setup; false if ctx ended first.
func (b *bridge) lock(ctx context.Context) bool {
	select {
	case b.setup <- struct{}{}:
		return true
	case <-ctx.Done():
		return false
	}
}

func (b *bridge) unlock() { <-b.setup }

type dialed struct {
	t   Target
	err error
}

// start sets the first session: Pigeonhole, or the Approval server while the owner is asked.
func (b *bridge) start() error {
	first := make(chan dialed, 1)
	go func() {
		t, err := b.c.Dial(b.ctx, false)
		first <- dialed{t, err}
	}()
	var pending chan struct{} // nil: never
	if a := b.c.Approval; a != nil {
		a.init()
		pending = a.pending
	}
	select {
	case d := <-first:
		if d.err != nil {
			return d.err
		}
		s, err := b.connect(d.t)
		if err != nil {
			return err
		}
		b.setCurrent(s)
		return nil
	case <-pending:
	}
	here, there := mcp.NewInMemoryTransports()
	if _, err := b.c.Approval.Server.Connect(b.ctx, there, nil); err != nil {
		return err
	}
	conn, err := here.Connect(b.ctx)
	if err != nil {
		return err
	}
	b.first = first
	b.setCurrent(newSession(conn, nil))
	return nil
}

// awaitApproval replaces the Approval server with Pigeonhole once the owner approved.
func (b *bridge) awaitApproval() {
	pause := time.Second
	for d := <-b.first; ; {
		var err error
		if err = d.err; err == nil {
			if err = b.approved(d.t); err == nil {
				return
			}
		}
		switch {
		case b.ctx.Err() != nil:
			return
		case errors.Is(err, ErrAccess):
			b.fail(err)
			return
		case errors.Is(err, ErrApprovalExpired):
			// Asking again on its own would nag an owner who is away.
			b.c.Approval.expire()
			select {
			case <-b.ctx.Done():
				return
			case <-b.c.Approval.retry:
			}
			pause = time.Second
		default: // Pigeonhole restarted or is busy
			if !sleep(b.ctx, pause) {
				return
			}
			pause = min(2*pause, approvalPauseMax)
		}
		d.t, d.err = b.c.Dial(b.ctx, false)
	}
}

func (b *bridge) approved(t Target) error {
	if !b.lock(b.ctx) {
		return b.ctx.Err()
	}
	defer b.unlock()
	ctx, cancel := context.WithTimeout(b.ctx, b.c.ReconnectWait)
	defer cancel()
	s, err := b.resume(ctx, t)
	if err != nil {
		return err
	}
	// The Approval session is left open: it may still be answering, and costs nothing.
	b.setCurrent(s)
	return nil
}

func newSession(conn mcp.Connection, rt *bridgeRT) *session {
	return &session{conn: conn, rt: rt, calls: map[jsonrpc.ID]*sentCall{}, internal: map[jsonrpc.ID]chan *jsonrpc.Response{}}
}

func (b *bridge) connect(t Target) (*session, error) {
	rt := &bridgeRT{token: t.Token, base: http.DefaultTransport}
	conn, err := (&mcp.StreamableClientTransport{
		Endpoint: t.Endpoint, HTTPClient: &http.Client{Transport: rt}, DisableStandaloneSSE: true,
	}).Connect(b.ctx)
	if err != nil {
		return nil, err
	}
	return newSession(conn, rt), nil
}

// resume opens a session and repeats the client's handshake on it. The caller holds setup.
func (b *bridge) resume(ctx context.Context, t Target) (*session, error) {
	s, err := b.connect(t)
	if err != nil {
		return nil, err
	}
	go b.pump(s)
	b.mu.Lock()
	initReq, hello := b.init, b.hello
	b.mu.Unlock()
	if initReq == nil {
		return s, nil // the client has not started its handshake yet
	}
	err = func() error {
		resp, err := b.request(ctx, s, "initialize", initReq.Params)
		if err != nil {
			return err
		}
		if resp.Error != nil {
			return resp.Error
		}
		s.initialized = true
		if err := s.conn.Write(b.ctx, &jsonrpc.Request{Method: "notifications/initialized", Params: json.RawMessage("{}")}); err != nil {
			return err
		}
		if hello != nil {
			// A refusal (access paused) is not final: the client sees it on its own calls.
			_, err = b.request(ctx, s, "tools/call", hello)
		}
		return err
	}()
	if err != nil {
		s.end()
		if s.rt.refused.Load() {
			return nil, ErrAccess
		}
		return nil, err
	}
	// Pigeonhole may have been updated since the client listed the tools.
	_ = b.local.Write(b.ctx, &jsonrpc.Request{Method: "notifications/tools/list_changed", Params: json.RawMessage("{}")})
	return s, nil
}

// request makes a call of the bridge's own.
func (b *bridge) request(ctx context.Context, s *session, method string, params json.RawMessage) (*jsonrpc.Response, error) {
	id, err := jsonrpc.MakeID(fmt.Sprintf("pigeonhole-bridge-%d", b.seq.Add(1)))
	if err != nil {
		return nil, err
	}
	ch := make(chan *jsonrpc.Response, 1)
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil, errUnavailable
	}
	s.internal[id] = ch
	s.mu.Unlock()
	if err := s.conn.Write(ctx, &jsonrpc.Request{ID: id, Method: method, Params: params}); err != nil {
		return nil, err
	}
	select {
	case r, ok := <-ch:
		if !ok {
			return nil, errUnavailable
		}
		return r, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// live returns the current session, opening a new one if it was lost. It gives up when ctx
// ends.
func (b *bridge) live(ctx context.Context) (*session, error) {
	if s := b.current(); s != nil {
		return s, nil
	}
	if !b.lock(ctx) {
		return nil, errUnavailable
	}
	defer b.unlock()
	return b.liveLocked(ctx)
}

func (b *bridge) liveLocked(ctx context.Context) (*session, error) {
	for pause := reconnectPauseMin; ; pause = min(2*pause, reconnectPauseMax) {
		if s := b.current(); s != nil { // another call reconnected
			return s, nil
		}
		t, err := b.c.Dial(ctx, true)
		if err == nil {
			var s *session
			if s, err = b.resume(ctx, t); err == nil {
				b.setCurrent(s)
				return s, nil
			}
		}
		if errors.Is(err, ErrAccess) {
			return nil, err
		}
		if !sleep(ctx, pause) {
			return nil, errUnavailable
		}
	}
}

func sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return true
	case <-ctx.Done():
		return false
	}
}

// lost drops a broken session and answers the calls that were running on it.
func (b *bridge) lost(s *session) {
	b.mu.Lock()
	if b.cur == s {
		b.cur = nil
	}
	b.mu.Unlock()
	for _, req := range s.end() {
		b.answer(req, errInterrupted)
	}
}

// answer ends a call that Pigeonhole did not answer. A tool call gets a tool error, which
// clients show to the model.
func (b *bridge) answer(req *jsonrpc.Request, err error) {
	resp := &jsonrpc.Response{ID: req.ID}
	if req.Method == "tools/call" {
		resp.Result, _ = json.Marshal(map[string]any{"isError": true, "content": []map[string]string{{"type": "text", "text": err.Error()}}})
	} else {
		resp.Error = &jsonrpc.Error{Code: jsonrpc.CodeInternalError, Message: "pigeonhole bridge: " + err.Error()}
	}
	_ = b.local.Write(b.ctx, resp)
}

// pump forwards what a session sends to the client until it breaks.
func (b *bridge) pump(s *session) {
	for {
		msg, err := s.conn.Read(b.ctx)
		if err != nil {
			if b.ctx.Err() == nil {
				b.lost(s)
			}
			return
		}
		if resp, ok := msg.(*jsonrpc.Response); ok {
			s.mu.Lock()
			ch := s.internal[resp.ID]
			delete(s.internal, resp.ID)
			s.mu.Unlock()
			req := (*jsonrpc.Request)(nil)
			if ch == nil {
				if req = s.take(resp.ID); req == nil {
					continue // already answered
				}
			}
			// The SDK reports a stream that ended without an answer as an error of its own,
			// which is not a JSON-RPC error of the server.
			var we *jsonrpc.Error
			if resp.Error != nil && !errors.As(resp.Error, &we) {
				if ch != nil {
					close(ch)
				} else {
					b.answer(req, errInterrupted)
				}
				continue
			}
			if ch != nil {
				s.negotiated(resp)
				ch <- resp
				continue
			}
			b.note(s, req, resp)
		}
		if err := b.local.Write(b.ctx, msg); err != nil {
			b.fail(nil) // the client is gone
			return
		}
	}
}

// negotiated picks the protocol version out of an initialize result.
func (s *session) negotiated(resp *jsonrpc.Response) {
	var ir struct {
		ProtocolVersion string `json:"protocolVersion"`
	}
	if s.rt != nil && resp.Error == nil && json.Unmarshal(resp.Result, &ir) == nil && ir.ProtocolVersion != "" {
		s.rt.version.Store(ir.ProtocolVersion)
	}
}

// note remembers what a later session has to repeat.
func (b *bridge) note(s *session, req *jsonrpc.Request, resp *jsonrpc.Response) {
	if resp.Error != nil {
		return
	}
	switch req.Method {
	case "initialize":
		s.negotiated(resp)
	case "tools/call":
		var p struct {
			Name string `json:"name"`
		}
		var r struct {
			IsError bool `json:"isError"`
		}
		if json.Unmarshal(req.Params, &p) == nil && p.Name == "hello" && json.Unmarshal(resp.Result, &r) == nil && !r.IsError {
			b.mu.Lock()
			b.hello = req.Params
			b.mu.Unlock()
		}
	}
}

// readLocal forwards the client's messages until EOF.
func (b *bridge) readLocal() error {
	for {
		msg, err := b.local.Read(b.ctx)
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
		req, ok := msg.(*jsonrpc.Request)
		switch {
		case ok && req.Method == "initialize" && req.IsCall():
			b.initialize(req)
		case ok && req.IsCall():
			b.mu.Lock()
			b.open[req.ID] = true
			b.mu.Unlock()
			// Calls may long-poll (wait_for_messages): do not block later messages.
			go b.call(req)
		default:
			b.notify(msg)
		}
	}
}

// initialize forwards the client's handshake. It holds setup, so a session that is being set up
// either gets it here or repeats it, never both or neither.
func (b *bridge) initialize(req *jsonrpc.Request) {
	if !b.lock(b.ctx) {
		return
	}
	defer b.unlock()
	b.mu.Lock()
	b.init, b.hello = nil, nil
	b.mu.Unlock()
	b.forward(req, b.liveLocked)
	b.mu.Lock()
	b.init = req
	b.mu.Unlock()
}

// call forwards one call and forgets it once it was delivered or answered.
func (b *bridge) call(req *jsonrpc.Request) {
	b.forward(req, b.live)
	b.mu.Lock()
	delete(b.open, req.ID)
	delete(b.cancelled, req.ID)
	b.mu.Unlock()
}

// forward delivers a call to a live session, or answers it so that the client does not hang.
func (b *bridge) forward(req *jsonrpc.Request, live func(context.Context) (*session, error)) {
	ctx, cancel := context.WithTimeout(b.ctx, b.c.ReconnectWait)
	defer cancel()
	for sends := 1; ; sends++ {
		s, err := live(ctx)
		if b.ctx.Err() != nil || b.isCancelled(req.ID) {
			return // nobody waits: a message must not go out after the client gave up on it
		}
		if err != nil {
			b.answer(req, err)
			if errors.Is(err, ErrAccess) {
				b.fail(err)
			}
			return
		}
		s.add(req)
		if err = s.conn.Write(b.ctx, req); err == nil {
			if !s.delivered(req.ID) {
				b.answer(req, errInterrupted)
			}
			return
		}
		if b.ctx.Err() != nil || s.take(req.ID) == nil {
			return
		}
		refused := s.rt != nil && s.rt.refused.Load()
		again := refused || notSent(err)
		var ue *url.Error
		if again || errors.As(err, &ue) {
			b.lost(s)
		}
		switch {
		case again && sends < maxSends:
			continue
		case refused:
			b.answer(req, ErrAccess)
			b.fail(ErrAccess)
		case again:
			b.answer(req, errUnavailable)
		case ue != nil:
			b.answer(req, errInterrupted)
		default:
			b.answer(req, err)
		}
		return
	}
}

// cancel notes that the client gave up on a call that is still waiting for a session.
func (b *bridge) cancel(n *jsonrpc.Request) {
	var p struct {
		RequestID any `json:"requestId"`
	}
	if json.Unmarshal(n.Params, &p) != nil {
		return
	}
	id, err := jsonrpc.MakeID(p.RequestID)
	if err != nil {
		return
	}
	b.mu.Lock()
	if b.open[id] {
		b.cancelled[id] = true
	}
	b.mu.Unlock()
}

func (b *bridge) isCancelled(id jsonrpc.ID) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.cancelled[id]
}

// notify forwards a notification or an answer to the current session, if there is one.
func (b *bridge) notify(msg jsonrpc.Message) {
	s := b.current()
	if req, ok := msg.(*jsonrpc.Request); ok {
		switch req.Method {
		case "notifications/cancelled":
			b.cancel(req)
		case "notifications/initialized":
			if s != nil && s.initialized {
				return // resume sent it
			}
		}
	}
	if s != nil {
		_ = s.conn.Write(b.ctx, msg) // a lost session shows on the next call
	}
}
