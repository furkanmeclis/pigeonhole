// Command pigeonholed is the Pigeonhole sidecar.
//
//	pigeonholed serve [--control-token-env NAME] [--log-level info] [--exit-on-stdin-eof]
//	pigeonholed mcp-stdio [--client-name NAME]   (approval in Pigeonhole; Keychain)
//	pigeonholed mcp-stdio [--token wag_...]       (or env PIGEONHOLE_AGENT_TOKEN)
//	pigeonholed watch --project ID [--since CURSOR] (new events as JSON lines)
//	pigeonholed version
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rs/zerolog"

	"github.com/furkanmeclis/pigeonhole/sidecar/internal/app"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/control"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/keychain"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/mcpserver"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/paths"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/stdioauth"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/store"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/watch"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "0.0.1"

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var code int
	switch os.Args[1] {
	case "serve":
		code = serve(ctx, os.Args[2:])
	case "mcp-stdio":
		code = mcpStdio(ctx, os.Args[2:])
	case "watch":
		code = watchCmd(ctx, os.Args[2:])
	case "version", "--version", "-v":
		fmt.Println(version)
	default:
		usage()
		code = 2
	}
	stop()
	os.Exit(code)
}

// watchStdin reads r until EOF or an error, then calls stop. When the parent process dies
// its end of the pipe closes, so the sidecar shuts down instead of being orphaned.
func watchStdin(r io.Reader, stop func()) {
	_, _ = io.Copy(io.Discard, r)
	stop()
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage: pigeonholed serve [--control-token-env NAME] [--log-level LEVEL] [--exit-on-stdin-eof] | pigeonholed mcp-stdio [--client-name NAME] [--token TOKEN] | pigeonholed watch --project ID [--since CURSOR] [--alerts-only] [--include-own=false] [--client-name NAME] | pigeonholed version")
}

func serve(ctx context.Context, args []string) int {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	tokenEnv := fs.String("control-token-env", "PIGEONHOLE_CONTROL_TOKEN", "environment variable holding the control API token (>= 32 chars)")
	level := fs.String("log-level", "info", "log level: trace|debug|info|warn|error")
	stdinEOF := fs.Bool("exit-on-stdin-eof", false, "shut down gracefully when stdin reaches EOF (used by the desktop shell so the sidecar never outlives it)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *stdinEOF {
		// The parent owns our stdout/stderr pipes too. Once it is gone, a log write would
		// raise SIGPIPE and kill us mid-shutdown; ignore it so writes just fail.
		signal.Ignore(syscall.SIGPIPE)
		var cancel context.CancelFunc
		ctx, cancel = context.WithCancel(ctx)
		defer cancel()
		go watchStdin(os.Stdin, cancel)
	}
	lvl, err := zerolog.ParseLevel(*level)
	if err != nil {
		fmt.Fprintln(os.Stderr, "invalid --log-level:", *level)
		return 2
	}
	log := zerolog.New(os.Stderr).Level(lvl).With().Timestamp().Logger()
	tok, err := app.TokenFromEnv(*tokenEnv)
	if err != nil {
		log.Error().Err(err).Msg("control token")
		return 2
	}
	if err := app.Run(ctx, app.Config{ControlToken: tok, Version: version, Log: log, Ready: os.Stdout}); err != nil {
		if errors.Is(err, app.ErrAlreadyRunning) {
			fmt.Fprintln(os.Stderr, "Pigeonhole is already running")
			return 3
		}
		var newer *store.NewerDataError
		if errors.As(err, &newer) {
			log.Error().Err(err).Msg("serve refused")
			writeNewerData(os.Stdout, newer)
			return exitNewerData
		}
		log.Error().Err(err).Msg("serve failed")
		return 1
	}
	return 0
}

// exitNewerData is the exit code of `serve` when a newer version upgraded the data. Restarting
// does not help: the desktop shell stops trying and tells the owner to update.
const exitNewerData = 4

// writeNewerData prints the line that takes the place of the ready line, for the shell:
// {"ready":false,"error":"newer_data","app_version":"0.0.9"}.
func writeNewerData(w io.Writer, e *store.NewerDataError) {
	b, _ := json.Marshal(struct {
		Ready      bool   `json:"ready"`
		Error      string `json:"error"`
		AppVersion string `json:"app_version"`
	}{false, "newer_data", e.AppVersion})
	fmt.Fprintf(w, "%s\n", b)
}

func mcpStdio(ctx context.Context, args []string) int {
	fs := flag.NewFlagSet("mcp-stdio", flag.ContinueOnError)
	token := fs.String("token", "", "manual agent token (wag_...); env PIGEONHOLE_AGENT_TOKEN takes precedence and is preferred. Without one the bridge asks for approval in Pigeonhole and keeps its connection in the Keychain")
	clientName := fs.String("client-name", "stdio client", "name shown in Pigeonhole's approval dialog")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	tok := os.Getenv("PIGEONHOLE_AGENT_TOKEN")
	_ = os.Unsetenv("PIGEONHOLE_AGENT_TOKEN")
	if *token != "" {
		fmt.Fprintln(os.Stderr, "warning: --token is visible in the process list; set PIGEONHOLE_AGENT_TOKEN instead")
		if tok == "" {
			tok = *token
		}
	}
	home, err := paths.Home()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	_, err = control.ReadRuntime(home)
	if errors.Is(err, control.ErrNotRunning) {
		fmt.Fprintln(os.Stderr, "Pigeonhole is not running")
		return 2
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "cannot read runtime.json:", err)
		return 2
	}
	cfg := control.BridgeConfig{Local: &mcp.StdioTransport{}}
	if tok != "" {
		// The port can change when Pigeonhole restarts, so every Dial starts from runtime.json.
		cfg.Dial = func(context.Context, bool) (control.Target, error) {
			rt, err := control.ReadRuntime(home)
			return control.Target{Endpoint: rt.MCPEndpoint(), Token: func(context.Context) (string, error) { return tok, nil }}, err
		}
	} else {
		kc, err := stdioKeychain()
		if err != nil {
			fmt.Fprintln(os.Stderr, "keychain unavailable:", err)
			return 2
		}
		approval := &control.Approval{}
		approval.Server = mcpserver.Stub(approval.Message)
		cfg.Approval = approval
		cfg.Dial = func(ctx context.Context, again bool) (control.Target, error) {
			rt, err := control.ReadRuntime(home)
			if err != nil {
				return control.Target{}, err
			}
			src, err := stdioauth.Start(ctx, stdioauth.Config{
				Base: fmt.Sprintf("http://127.0.0.1:%d", rt.MCPPort), Keychain: kc, Service: keychain.Service,
				ClientName: *clientName, Out: os.Stderr,
				// A restart before the owner answers resumes the same request (0600 file).
				PendingDir: home, OnPending: approval.Pending,
				// Only the first connection may ask the owner: a revoked agent must not ask again.
				NoPrompt: again,
			})
			if err != nil {
				return control.Target{}, bridgeErr(err)
			}
			return control.Target{Endpoint: rt.MCPEndpoint(), Token: src.Token}, nil
		}
	}
	if err := control.RunBridge(ctx, cfg); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}

// bridgeErr tells the bridge which failures are final and which wait for the owner.
func bridgeErr(err error) error {
	switch {
	case errors.Is(err, stdioauth.ErrRefused), errors.Is(err, stdioauth.ErrDenied):
		return fmt.Errorf("%w: %v", control.ErrAccess, err)
	case errors.Is(err, stdioauth.ErrExpired):
		return control.ErrApprovalExpired
	}
	return err
}

// watchCmd prints the events of one project as JSON lines until it is interrupted. It connects
// like mcp-stdio: PIGEONHOLE_AGENT_TOKEN, or approval in Pigeonhole kept under --client-name.
func watchCmd(ctx context.Context, args []string) int {
	fs := flag.NewFlagSet("watch", flag.ContinueOnError)
	project := fs.String("project", "", "project id from list_projects (required)")
	since := fs.String("since", "", "first print what came after this point: the cursor of an earlier line, or an RFC 3339 time")
	alertsOnly := fs.Bool("alerts-only", false, "only messages that match one of the owner's keywords, and history events")
	includeOwn := fs.Bool("include-own", true, "also print messages sent from the linked account")
	clientName := fs.String("client-name", "Pigeonhole watch", "name shown in Pigeonhole's approval dialog")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *project == "" || fs.NArg() > 0 {
		fmt.Fprintln(os.Stderr, "usage: pigeonholed watch --project ID [flags]")
		fs.PrintDefaults()
		return 2
	}
	tok := os.Getenv("PIGEONHOLE_AGENT_TOKEN")
	_ = os.Unsetenv("PIGEONHOLE_AGENT_TOKEN")
	home, err := paths.Home()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	var kc keychain.Store
	if tok == "" {
		if kc, err = stdioKeychain(); err != nil {
			fmt.Fprintln(os.Stderr, "keychain unavailable:", err)
			return 2
		}
	}
	// The port can change when Pigeonhole restarts, so every connection starts from runtime.json.
	dial := func(ctx context.Context, again bool) (watch.Target, error) {
		rt, err := control.ReadRuntime(home)
		if err != nil {
			return watch.Target{}, err
		}
		t := watch.Target{Endpoint: rt.MCPEndpoint(), Token: func(context.Context) (string, error) { return tok, nil }}
		if tok != "" {
			return t, nil
		}
		// Only the first connection may ask the owner: a revoked agent must not ask again.
		src, err := stdioauth.Start(ctx, stdioauth.Config{
			Base: fmt.Sprintf("http://127.0.0.1:%d", rt.MCPPort), Keychain: kc, Service: keychain.Service,
			ClientName: *clientName, Out: os.Stderr, PendingDir: home, NoPrompt: again,
		})
		if err != nil {
			return watch.Target{}, refused(err)
		}
		t.Token = func(ctx context.Context) (string, error) {
			s, err := src.Token(ctx)
			return s, refused(err)
		}
		return t, nil
	}
	err = watch.Run(ctx, watch.Config{Dial: dial, Version: version, Project: *project, Since: *since, AlertsOnly: *alertsOnly,
		ExcludeOwn: !*includeOwn, Out: os.Stdout, Log: os.Stderr})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}

// refused marks a connection that Pigeonhole no longer accepts as final for watch.
func refused(err error) error {
	if errors.Is(err, stdioauth.ErrRefused) {
		return fmt.Errorf("%w: %v", watch.ErrAccess, err)
	}
	return err
}

// stdioKeychain is the login Keychain, or an in-memory store with PIGEONHOLE_DEV_NO_KEYCHAIN=1
// (tests and demo runs: the approval is then not remembered).
func stdioKeychain() (keychain.Store, error) {
	if os.Getenv("PIGEONHOLE_DEV_NO_KEYCHAIN") == "1" {
		fmt.Fprintln(os.Stderr, "PIGEONHOLE_DEV_NO_KEYCHAIN=1: the approval is not stored")
		return &keychain.Memory{}, nil
	}
	return keychain.System()
}
