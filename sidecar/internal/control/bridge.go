package control

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"syscall"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// RuntimeFile is the file (in the data directory) where `serve` publishes its ports.
const RuntimeFile = "runtime.json"

// Runtime describes a running `pigeonholed serve`.
type Runtime struct {
	MCPPort     int    `json:"mcp_port"`
	ControlPort int    `json:"control_port"`
	PID         int    `json:"pid"`
	Version     string `json:"version"`
}

// ErrNotRunning means no live `pigeonholed serve` was found.
var ErrNotRunning = errors.New("Pigeonhole is not running")

// WriteRuntime atomically writes home/runtime.json with mode 0600.
func WriteRuntime(home string, rt Runtime) error {
	b, err := json.Marshal(rt)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(home, ".runtime-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name) // no-op after a successful rename
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, filepath.Join(home, RuntimeFile))
}

// RemoveRuntime deletes home/runtime.json (errors ignored).
func RemoveRuntime(home string) { _ = os.Remove(filepath.Join(home, RuntimeFile)) }

// ReadRuntime reads home/runtime.json. ErrNotRunning if it is missing, malformed or names a
// process that no longer exists.
func ReadRuntime(home string) (Runtime, error) {
	b, err := os.ReadFile(filepath.Join(home, RuntimeFile))
	if errors.Is(err, os.ErrNotExist) {
		return Runtime{}, ErrNotRunning
	}
	if err != nil {
		return Runtime{}, err
	}
	var rt Runtime
	if err := json.Unmarshal(b, &rt); err != nil || rt.MCPPort <= 0 || rt.MCPPort > 65535 {
		return Runtime{}, ErrNotRunning
	}
	if rt.PID > 0 {
		if err := syscall.Kill(rt.PID, 0); errors.Is(err, syscall.ESRCH) {
			return Runtime{}, ErrNotRunning
		}
	}
	return rt, nil
}

// MCPEndpoint is the MCP URL for a runtime.
func (rt Runtime) MCPEndpoint() string { return fmt.Sprintf("http://127.0.0.1:%d/mcp", rt.MCPPort) }

// TokenFunc returns the bearer token for the next request (it may refresh it).
type TokenFunc func(ctx context.Context) (string, error)

// bridgeRT adds the agent's bearer token and, once known, the negotiated MCP protocol version
// to every request (the raw client connection is not told about the initialize result).
type bridgeRT struct {
	token TokenFunc
	base  http.RoundTripper

	mu      sync.Mutex
	version string
}

func (b *bridgeRT) setVersion(v string) {
	b.mu.Lock()
	b.version = v
	b.mu.Unlock()
}

func (b *bridgeRT) RoundTrip(r *http.Request) (*http.Response, error) {
	tok, err := b.token(r.Context())
	if err != nil {
		return nil, fmt.Errorf("pigeonhole bridge: no token: %w", err)
	}
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+tok)
	b.mu.Lock()
	v := b.version
	b.mu.Unlock()
	if v != "" && r.Header.Get("Mcp-Protocol-Version") == "" {
		r.Header.Set("Mcp-Protocol-Version", v)
	}
	return b.base.RoundTrip(r)
}

// fatalWriteErr reports whether a remote write error means the sidecar is gone: the HTTP
// round trip itself failed (connection refused/reset, EOF) or the session no longer exists
// (404, e.g. the sidecar restarted).
func fatalWriteErr(err error) bool {
	if errors.Is(err, mcp.ErrSessionMissing) {
		return true
	}
	var ue *url.Error
	return errors.As(err, &ue)
}

// Bridge pumps JSON-RPC messages between a local transport (stdio for `pigeonholed mcp-stdio`)
// and the Pigeonhole MCP server's streamable HTTP endpoint, authenticating with token. It
// returns nil when the local side closes (EOF) and an error when the remote side fails.
func Bridge(ctx context.Context, local mcp.Transport, endpoint, token string) error {
	return BridgeAuth(ctx, local, endpoint, func(context.Context) (string, error) { return token, nil })
}

// BridgeAuth is Bridge with a token source (OAuth access tokens that refresh).
func BridgeAuth(ctx context.Context, local mcp.Transport, endpoint string, token TokenFunc) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	lc, err := local.Connect(ctx)
	if err != nil {
		return err
	}
	defer lc.Close()
	rt := &bridgeRT{token: token, base: http.DefaultTransport}
	remote := &mcp.StreamableClientTransport{
		Endpoint:             endpoint,
		HTTPClient:           &http.Client{Transport: rt},
		DisableStandaloneSSE: true,
	}
	rc, err := remote.Connect(ctx)
	if err != nil {
		return err
	}
	defer rc.Close()

	var initMu sync.Mutex
	var initID jsonrpc.ID
	initPending := false

	errc := make(chan error, 3)
	var wg sync.WaitGroup

	// writeRemote forwards one message; a failed call is answered locally so the client
	// does not hang.
	writeRemote := func(msg jsonrpc.Message) {
		err := rc.Write(ctx, msg)
		if err == nil || ctx.Err() != nil {
			return
		}
		if req, ok := msg.(*jsonrpc.Request); ok && req.IsCall() {
			_ = lc.Write(ctx, &jsonrpc.Response{ID: req.ID, Error: &jsonrpc.Error{Code: jsonrpc.CodeInternalError, Message: "pigeonhole bridge: " + err.Error()}})
		}
		if fatalWriteErr(err) {
			// The SDK reports a failed HTTP round trip as a transient rejection and never
			// fails the connection; with no standalone SSE nothing else would notice.
			select {
			case errc <- fmt.Errorf("Pigeonhole connection lost: %w", err):
			default:
			}
		}
	}

	// The local reader is itself counted in wg, so its wg.Add calls for in-flight writes
	// always happen while the counter is > 0 (Add racing with Wait is a WaitGroup misuse).
	wg.Add(1)
	go func() { // local -> remote
		defer wg.Done()
		for {
			msg, err := lc.Read(ctx)
			if err != nil {
				if errors.Is(err, io.EOF) || ctx.Err() != nil {
					err = nil
				}
				errc <- err
				return
			}
			req, isReq := msg.(*jsonrpc.Request)
			if isReq && req.Method == "initialize" {
				initMu.Lock()
				initID, initPending = req.ID, true
				initMu.Unlock()
			}
			if isReq && req.IsCall() && req.Method != "initialize" {
				// Calls may long-poll (wait_for_messages): do not block later messages.
				wg.Add(1)
				go func() { defer wg.Done(); writeRemote(msg) }()
				continue
			}
			writeRemote(msg)
		}
	}()

	go func() { // remote -> local
		for {
			msg, err := rc.Read(ctx)
			if err != nil {
				if ctx.Err() != nil {
					err = nil
				}
				errc <- fmt.Errorf("Pigeonhole connection lost: %w", err)
				return
			}
			if resp, ok := msg.(*jsonrpc.Response); ok {
				initMu.Lock()
				if initPending && resp.ID == initID {
					initPending = false
					var ir struct {
						ProtocolVersion string `json:"protocolVersion"`
					}
					if json.Unmarshal(resp.Result, &ir) == nil && ir.ProtocolVersion != "" {
						rt.setVersion(ir.ProtocolVersion)
					}
				}
				initMu.Unlock()
			}
			if err := lc.Write(ctx, msg); err != nil {
				errc <- nil // local side gone
				return
			}
		}
	}()

	err = <-errc
	cancel()
	_ = lc.Close() // unblocks the local reader
	wg.Wait()
	if err != nil && errors.Is(err, context.Canceled) {
		err = nil
	}
	return err
}
