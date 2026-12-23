// Package watch follows a project's monitor and prints each event as one JSON line
// (`pigeonholed watch`), so that an agent is woken by a new message and not by every empty
// wait_for_messages.
//
// It is an ordinary client of the MCP server: project scope, masking, pause, revocation and the
// audit log apply as they do to any agent.
package watch

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// ErrAccess means Pigeonhole refused the connection (the agent was revoked or the owner said
// no). Run does not try again.
var ErrAccess = errors.New("access refused by Pigeonhole")

const (
	waitSeconds = 55 // wait_for_messages' maximum
	callTimeout = 90 * time.Second
	backoffMin  = time.Second
	backoffMax  = 30 * time.Second
)

// Target is where and as whom to connect.
type Target struct {
	Endpoint string
	Token    func(ctx context.Context) (string, error)
}

// Config configures Run.
type Config struct {
	// Dial finds the running Pigeonhole. It is called again after the connection was lost
	// (again is then true). An error wrapping ErrAccess ends Run; so does any error of the
	// first call.
	Dial       func(ctx context.Context, again bool) (Target, error)
	Version    string
	Project    string
	Since      string // cursor or RFC 3339 time; "" = only new events
	AlertsOnly bool
	ExcludeOwn bool
	Out        io.Writer // JSON lines
	Log        io.Writer // notes for people; never message content

	wait    int           // tests: seconds per wait
	backoff time.Duration // tests: first pause
}

// fatalError is an answer that trying again will not change.
type fatalError struct{ error }

func (e fatalError) Unwrap() error { return e.error }

type watcher struct {
	c      Config
	cursor string
	worked bool // a wait succeeded since the last pause
}

// Run prints events until ctx ends (nil) or Pigeonhole refuses to go on (the reason). A monitor
// that was closed and a lost connection are resumed from the last cursor.
func Run(ctx context.Context, c Config) error {
	if c.wait <= 0 {
		c.wait = waitSeconds
	}
	if c.backoff <= 0 {
		c.backoff = backoffMin
	}
	w := &watcher{c: c, cursor: c.Since}
	pause, down := c.backoff, false
	for again := false; ; again = true {
		err := w.session(ctx, again)
		if ctx.Err() != nil {
			return nil
		}
		var fe fatalError
		if errors.As(err, &fe) {
			return fe.error
		}
		if errors.Is(err, ErrAccess) {
			return err
		}
		if w.worked {
			pause, down, w.worked = c.backoff, false, false
		}
		if !down {
			fmt.Fprintln(c.Log, "Connection to Pigeonhole lost; trying again:", err)
			down = true
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(pause):
		}
		pause = min(2*pause, backoffMax)
	}
}

// bearer adds the token and remembers a refusal: the MCP client reports it as plain text only.
type bearer struct {
	token   func(ctx context.Context) (string, error)
	refused atomic.Bool
}

func (b *bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	tok, err := b.token(r.Context())
	if err != nil {
		if errors.Is(err, ErrAccess) {
			b.refused.Store(true)
		}
		return nil, err
	}
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+tok)
	resp, err := http.DefaultTransport.RoundTrip(r)
	if err == nil && resp.StatusCode == http.StatusUnauthorized {
		b.refused.Store(true)
	}
	return resp, err
}

// session connects and follows the project until something fails.
func (w *watcher) session(ctx context.Context, again bool) error {
	t, err := w.c.Dial(ctx, again)
	if err != nil {
		if !again {
			return fatalError{err}
		}
		return err
	}
	b := &bearer{token: t.Token}
	err = w.follow(ctx, t.Endpoint, b)
	if err != nil && b.refused.Load() {
		return ErrAccess
	}
	return err
}

func (w *watcher) follow(ctx context.Context, endpoint string, b *bearer) error {
	client := mcp.NewClient(&mcp.Implementation{Name: "pigeonholed watch", Version: w.c.Version}, nil)
	cs, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: endpoint, HTTPClient: &http.Client{Transport: b},
		DisableStandaloneSSE: true, MaxRetries: -1}, nil)
	if err != nil {
		return err
	}
	defer cs.Close()
	if err := call(ctx, cs, "hello", map[string]any{"client": "pigeonholed watch", "purpose": "print new events of one project"}, nil); err != nil {
		return err
	}
	for {
		if err := w.monitor(ctx, cs); !isClosed(err) {
			return err
		}
		if !w.worked { // closed before a single wait: do not spin
			return errors.New("the monitor closes at once")
		}
		w.worked = false
	}
}

// monitor opens a monitor at the cursor and prints its events until a call fails.
func (w *watcher) monitor(ctx context.Context, cs *mcp.ClientSession) error {
	args := map[string]any{"project_id": w.c.Project, "alerts_only": w.c.AlertsOnly, "include_own": !w.c.ExcludeOwn}
	if w.cursor != "" {
		args["since"] = w.cursor
	}
	var o struct {
		MonitorID string `json:"monitor_id"`
		Truncated bool   `json:"truncated"`
		Cursor    string `json:"cursor"`
	}
	if err := call(ctx, cs, "open_monitor", args, &o); err != nil {
		return err
	}
	defer func() { // the monitor would otherwise stay open until it is idle for 10 minutes
		cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer cancel()
		_ = call(cctx, cs, "close_monitor", map[string]any{"monitor_id": o.MonitorID}, nil)
	}()
	if o.Truncated {
		if err := w.gap(0); err != nil {
			return err
		}
	}
	w.cursor = o.Cursor
	for {
		var b struct {
			Events  []map[string]json.RawMessage `json:"events"`
			Dropped int                          `json:"dropped"`
			Cursor  string                       `json:"cursor"`
		}
		if err := call(ctx, cs, "wait_for_messages", map[string]any{"monitor_id": o.MonitorID, "timeout_s": w.c.wait}, &b); err != nil {
			return err
		}
		w.worked = true
		if b.Dropped > 0 {
			if err := w.gap(b.Dropped); err != nil {
				return err
			}
		}
		for i, ev := range b.Events {
			// Only the last line of a batch moves on: resuming from any line loses nothing.
			if i == len(b.Events)-1 {
				w.cursor = b.Cursor
			}
			if err := w.print(ev); err != nil {
				return err
			}
		}
		w.cursor = b.Cursor
	}
}

// gap reports events that were left out: the replay was cut (n = 0) or n were dropped.
func (w *watcher) gap(n int) error {
	line := map[string]json.RawMessage{"type": json.RawMessage(`"events_missing"`), "note": json.RawMessage(`"Some events were left out; read them with get_history."`)}
	if n > 0 {
		line["count"] = json.RawMessage(fmt.Sprint(n))
	}
	return w.print(line)
}

// print writes one line: the event with the cursor to resume from after it.
func (w *watcher) print(line map[string]json.RawMessage) error {
	c, err := json.Marshal(w.cursor)
	if err != nil {
		return err
	}
	line["cursor"] = c
	b, err := json.Marshal(line)
	if err != nil {
		return err
	}
	if _, err := w.c.Out.Write(append(b, '\n')); err != nil {
		return fatalError{fmt.Errorf("writing output: %w", err)}
	}
	return nil
}

// closedError is a monitor that ended without a refusal (idle, or the project's chats changed).
type closedError struct{ error }

func isClosed(err error) bool { var c closedError; return errors.As(err, &c) }

// call calls a tool and decodes its structured result into out (nil: ignored). A tool error is
// fatal unless it says that the monitor is closed or that the session is new.
func call(ctx context.Context, cs *mcp.ClientSession, name string, args map[string]any, out any) error {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	r, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		return err
	}
	if r.IsError {
		var msg string
		for _, c := range r.Content {
			if t, ok := c.(*mcp.TextContent); ok {
				msg += t.Text
			}
		}
		switch {
		case msg == "monitor closed", strings.HasPrefix(msg, "monitor not found"):
			return closedError{errors.New(msg)}
		case msg == "call hello first":
			return errors.New(msg)
		}
		return fatalError{errors.New(msg)}
	}
	if out == nil {
		return nil
	}
	b, err := json.Marshal(r.StructuredContent)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, out)
}
