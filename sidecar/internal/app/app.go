// Package app wires the sidecar together for `pigeonholed serve`: data directory, databases,
// WhatsApp client, gate, monitor hub, limiter, MCP server, control API, listeners,
// background jobs and graceful shutdown.
package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rs/zerolog"

	"github.com/furkanmeclis/pigeonhole/sidecar/internal/alerts"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/clients"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/control"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/ext/transcribe"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/gate"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/histfill"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/limits"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/mcpserver"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/monitor"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/oauth"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/paths"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/privacy"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/quiet"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/store"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/wa"
)

// Default preferred ports.
const (
	DefaultMCPPort     = 47821
	DefaultControlPort = 47822
	portSpan           = 20 // try preferred .. preferred+portSpan
	keepBackups        = 5
	minTokenLen        = 32
)

// Config configures Run.
type Config struct {
	// ControlToken authenticates the control API (>= 32 chars).
	ControlToken string
	Version      string
	Log          zerolog.Logger
	// Ready receives exactly one line {"ready":true,"mcp_port":N,"control_port":M} once
	// both servers listen (stdout in production).
	Ready io.Writer
	// MCPPort / ControlPort are the preferred ports when settings have none (0 = defaults).
	MCPPort, ControlPort int
}

// TokenFromEnv reads the control token from env var name, requires >= 32 chars and removes
// the variable from the process environment.
func TokenFromEnv(name string) (string, error) {
	tok, ok := os.LookupEnv(name)
	_ = os.Unsetenv(name)
	if !ok || tok == "" {
		return "", fmt.Errorf("control token env %s is not set", name)
	}
	if len(tok) < minTokenLen {
		return "", fmt.Errorf("control token in %s is too short (need >= %d chars)", name, minTokenLen)
	}
	return tok, nil
}

// ListenPreferred listens on 127.0.0.1 at the port stored in settings[key] (else def); if it
// is busy it tries the next ports up to +20. The chosen port is persisted to settings[key].
func ListenPreferred(ctx context.Context, db *store.DB, key string, def int) (net.Listener, int, error) {
	pref := def
	if v, ok, err := db.GetSetting(ctx, key); err == nil && ok {
		if n, err := strconv.Atoi(v); err == nil && n > 0 && n <= 65535 {
			pref = n
		}
	}
	var lastErr error
	for p := pref; p <= pref+portSpan && p <= 65535; p++ {
		l, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(p)))
		if err != nil {
			lastErr = err
			continue
		}
		if err := db.SetSetting(ctx, key, strconv.Itoa(p)); err != nil {
			l.Close()
			return nil, 0, err
		}
		return l, p, nil
	}
	return nil, 0, fmt.Errorf("no free port in %d-%d for %s: %w", pref, pref+portSpan, key, lastErr)
}

// RotateBackups keeps the newest keep app-*.db files in dir (by modification time) and
// deletes the rest. A missing dir is not an error.
func RotateBackups(dir string, keep int) error {
	ents, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	type bf struct {
		name string
		mt   time.Time
	}
	var bs []bf
	for _, e := range ents {
		n := e.Name()
		if e.IsDir() || !strings.HasPrefix(n, "app-") || !strings.HasSuffix(n, ".db") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		bs = append(bs, bf{n, info.ModTime()})
	}
	if len(bs) <= keep {
		return nil
	}
	sort.Slice(bs, func(i, j int) bool {
		if !bs[i].mt.Equal(bs[j].mt) {
			return bs[i].mt.After(bs[j].mt)
		}
		return bs[i].name > bs[j].name
	})
	var errs []error
	for _, b := range bs[keep:] {
		if err := os.Remove(filepath.Join(dir, b.name)); err != nil && !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// LimiterKey is the setting that persists the account/day send window (JSON timestamps).
const LimiterKey = "limiter_day"

// restoreLimiter reloads the account/day window; future timestamps are clamped to now.
func restoreLimiter(ctx context.Context, db *store.DB, lim *limits.Limiter, log zerolog.Logger) {
	v, ok, err := db.GetSetting(ctx, LimiterKey)
	if err != nil || !ok || v == "" {
		return
	}
	var ts []time.Time
	if err := json.Unmarshal([]byte(v), &ts); err != nil {
		log.Warn().Err(err).Msg("limiter snapshot unreadable; starting empty")
		return
	}
	now := time.Now()
	for i := range ts {
		if ts[i].After(now) {
			ts[i] = now
		}
	}
	lim.Restore(ts)
}

func snapshotLimiter(ctx context.Context, db *store.DB, lim *limits.Limiter, log zerolog.Logger) {
	b, err := json.Marshal(lim.Snapshot())
	if err == nil {
		err = db.SetSetting(ctx, LimiterKey, string(b))
	}
	if err != nil {
		log.Error().Err(err).Msg("limiter snapshot failed")
	}
}

// ErrAlreadyRunning means another `pigeonholed serve` holds the data directory's lock.
var ErrAlreadyRunning = errors.New("Pigeonhole is already running")

// applyKillSwitch restores the persisted kill switch. It fails closed: if the setting
// cannot be read, sending is switched off.
func applyKillSwitch(ctx context.Context, db *store.DB, lim *limits.Limiter, log zerolog.Logger) {
	v, _, err := db.GetSetting(ctx, "kill_switch")
	if err != nil {
		lim.SetKill(true)
		lim.SetBlockReads(true)
		log.Error().Err(err).Msg("kill switch setting unreadable; kill switch ON and reading blocked (fail closed)")
		return
	}
	if v == "1" {
		lim.SetKill(true)
		log.Warn().Msg("kill switch is on")
	}
	blockReads, err := control.ReadBool(ctx, db, control.KillBlocksReadingKey, false)
	if err != nil {
		log.Error().Err(err).Msg("kill switch reading setting unreadable; reading blocked while the kill switch is on (fail closed)")
		blockReads = true
	}
	lim.SetBlockReads(blockReads)
}

// Run serves until ctx is done, then shuts down gracefully. The data directory is
// paths.Home() ($PIGEONHOLE_HOME in tests). ErrAlreadyRunning if another instance holds it.
func Run(parent context.Context, cfg Config) (err error) {
	ctx, cancelRun := context.WithCancel(parent)
	defer cancelRun()
	log := cfg.Log
	if len(cfg.ControlToken) < minTokenLen {
		return errors.New("control token too short")
	}
	if cfg.MCPPort == 0 {
		cfg.MCPPort = DefaultMCPPort
	}
	if cfg.ControlPort == 0 {
		cfg.ControlPort = DefaultControlPort
	}
	if cfg.Ready == nil {
		cfg.Ready = io.Discard
	}
	if err := paths.Ensure(); err != nil {
		return fmt.Errorf("data dir: %w", err)
	}
	home, err := paths.Home()
	if err != nil {
		return err
	}
	lock, err := lockHome(home)
	if err != nil {
		return err
	}
	defer lock.Close() // runs last: after DBs are closed

	db, err := store.Open(ctx, filepath.Join(home, "app.db"))
	if err != nil {
		return fmt.Errorf("app.db: %w", err)
	}
	defer db.Close()
	if err := RotateBackups(filepath.Join(home, "backups"), keepBackups); err != nil {
		log.Warn().Err(err).Msg("backup rotation failed")
	}

	client, err := wa.Open(ctx, filepath.Join(home, "wa.db"), db, log)
	if err != nil {
		return fmt.Errorf("wa.db: %w", err)
	}
	defer client.Close()
	// Both databases are open, so this build is the newest that used them.
	if err := db.SaveAppVersion(ctx, cfg.Version); err != nil {
		log.Warn().Err(err).Msg("app version not recorded")
	}

	g := gate.New(db.MembershipIndex, client.Resolver())
	if err := g.Reload(ctx); err != nil {
		return fmt.Errorf("gate: %w", err)
	}
	hub := monitor.New(nil)
	lim := limits.New(control.LoadLimits(ctx, db), nil)
	restoreLimiter(ctx, db, lim, log)
	applyKillSwitch(ctx, db, lim, log)
	// Keyword alerts (off by default) sit between the pipeline and the hub: they only see
	// messages the gate let through and the store kept.
	alerter := alerts.NewAlerter(hub, db, nil)
	alerter.Set(alerts.Load(ctx, db))
	pipe := &wa.Pipeline{Gate: g, Store: db, Hub: alerter, Log: log}
	client.SetPipeline(pipe) // fills Namer and LIDMap

	// Transcription extension (off by default): runs after the gate, on stored messages only.
	mediaDir := filepath.Join(home, "media")
	modelsDir := filepath.Join(home, "models")
	runner := transcribe.Runner{Home: home}
	var ctlAPI atomic.Pointer[control.API] // set below; job counts go to its SSE stream
	engines := transcribe.NewEngineFactory(runner, modelsDir)
	mgr := transcribe.NewManager(transcribe.Deps{
		Store: db, Gate: g, Hub: alerter, Media: client, MediaDir: mediaDir, Home: home,
		Seconds: wa.MediaSeconds, Engine: engines.Engine, RefreshTools: engines.Refresh, Log: log,
		OnJobs: func(running, queued int) {
			if a := ctlAPI.Load(); a != nil {
				a.PublishJobs(running, queued)
			}
		},
	})
	pipe.Ext = mgr

	// On-demand history (fetch_history): the phone's answer takes the pipeline's history path.
	filler := histfill.New(histfill.Deps{Req: client, Store: db, Gate: g, Hub: hub})
	client.OnHistoryFilled(filler.Filled)

	mcpH, mcpSrvInt := mcpserver.NewServer(mcpserver.Deps{
		Store: db, Gate: g, Hub: hub, Limiter: lim, Sender: client, Media: client,
		MediaDir: mediaDir, OutboxDir: filepath.Join(home, "outbox"), Log: log,
		Limits: func() limits.Config { return control.LoadLimits(context.Background(), db) },
		// Persist the account/day window after each counted send (also hourly and on exit).
		AfterSend:   func() { snapshotLimiter(context.Background(), db, lim, log) },
		Transcriber: mgr,
		Redact:      func(ctx context.Context) privacy.Config { return privacy.Load(ctx, db) },
		Keywords:    alerter,
		History:     filler,
		Quiet:       func(ctx context.Context) quiet.Config { return quiet.Load(ctx, db) },
		OnQueue: func() {
			if a := ctlAPI.Load(); a != nil {
				a.PublishQueue()
			}
		},
	})
	// Agents connect by owner approval (OAuth / device flow) on the MCP listener.
	broker := oauth.New(oauth.Deps{Store: db, Log: log})
	api := control.New(control.Deps{
		Store: db, WA: client, Gate: g, Hub: hub, Limiter: lim, Connect: broker,
		Dropped: pipe.Dropped, Token: cfg.ControlToken, Version: cfg.Version, Log: log, Ctx: ctx,
		Shutdown: cancelRun,
		Transcribe: &control.TranscribeDeps{Manager: mgr, Runner: runner, ModelsDir: modelsDir,
			Downloader: &transcribe.Downloader{Dir: modelsDir}},
		Keywords:     alerter,
		QuietChanged: mcpSrvInt.WakeQueue,
		Clients:      clientManager(log),
		BridgePath:   control.BridgePath(),
	})
	defer api.Close()
	ctlAPI.Store(api)
	alerter.SetNotifier(api.NotifyKeyword)

	mcpL, mcpPort, err := ListenPreferred(ctx, db, "mcp_port", cfg.MCPPort)
	if err != nil {
		return err
	}
	ctlL, ctlPort, err := ListenPreferred(ctx, db, "control_port", cfg.ControlPort)
	if err != nil {
		mcpL.Close()
		return err
	}
	api.SetMCPPort(mcpPort)
	base := func(net.Listener) context.Context { return ctx }
	mux := http.NewServeMux()
	mux.Handle("/mcp", mcpH)
	broker.Routes(mux)
	mcpSrv := &http.Server{
		Handler:           control.GuardHost(mux),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second, // WriteTimeout 0: long-poll up to 55s + SSE
		BaseContext:       base,
	}
	ctlSrv := &http.Server{
		Handler:           api,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second, // WriteTimeout 0: SSE
		BaseContext:       base,
	}
	errc := make(chan error, 2)
	go func() { errc <- serve(mcpSrv, mcpL) }()
	go func() { errc <- serve(ctlSrv, ctlL) }()

	if err := control.WriteRuntime(home, control.Runtime{MCPPort: mcpPort, ControlPort: ctlPort, PID: os.Getpid(), Version: cfg.Version}); err != nil {
		mcpSrv.Close()
		ctlSrv.Close()
		return fmt.Errorf("runtime.json: %w", err)
	}
	defer control.RemoveRuntime(home)

	ready, _ := json.Marshal(struct {
		Ready       bool `json:"ready"`
		MCPPort     int  `json:"mcp_port"`
		ControlPort int  `json:"control_port"`
	}{true, mcpPort, ctlPort})
	if _, err := fmt.Fprintf(cfg.Ready, "%s\n", ready); err != nil {
		log.Warn().Err(err).Msg("ready line write failed")
	}
	log.Info().Int("mcp_port", mcpPort).Int("control_port", ctlPort).Msg("pigeonholed serving")

	mgr.Start(ctx) // requeues interrupted jobs; before WhatsApp delivers new messages
	if client.Paired() {
		go func() {
			if err := client.Start(ctx); err != nil {
				log.Error().Err(err).Msg("whatsapp start failed")
			}
		}()
	}

	var bg sync.WaitGroup
	bg.Add(4)
	go func() {
		defer bg.Done()
		api.RunExpiry(ctx) // time-limited agents: revoked when their limit passes (also at start)
	}()
	go func() {
		defer bg.Done()
		mcpSrvInt.RunQueue(ctx) // quiet hours: queued sends go out when sending opens
	}()
	go func() {
		defer bg.Done()
		broker.Run(ctx)
	}()
	go func() {
		defer bg.Done()
		background(ctx, db, hub, pipe, lim, api, filepath.Join(home, "backups"), log)
	}()

	select {
	case <-ctx.Done():
	case err = <-errc:
		log.Error().Err(err).Msg("server failed; shutting down")
	}
	cancelRun() // stops the background loop, WA client context and in-flight requests

	// Graceful shutdown: stop accepting, wake waiters/streams, snapshot, disconnect, close.
	api.Close()
	for _, m := range hub.Active() {
		hub.Close(m.ID)
	}
	sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for _, s := range []*http.Server{mcpSrv, ctlSrv} {
		if serr := s.Shutdown(sctx); serr != nil {
			s.Close()
		}
	}
	bg.Wait()
	mgr.Wait() // workers stop on ctx; their subprocess groups are killed
	snapshotLimiter(context.Background(), db, lim, log)
	log.Info().Msg("pigeonholed stopped")
	return err // deferred: RemoveRuntime, api.Close, client.Close (disconnect), db.Close
}

func serve(s *http.Server, l net.Listener) error {
	if err := s.Serve(l); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// background runs the periodic jobs until ctx is done: every minute monitor sweep, held-event
// release and limiter GC; every hour retention, limiter snapshot and backup rotation.
func background(ctx context.Context, db *store.DB, hub *monitor.Hub, pipe *wa.Pipeline, lim *limits.Limiter, api *control.API, backups string, log zerolog.Logger) {
	hourly := func() {
		if err := db.Retain(ctx, time.Now()); err != nil && ctx.Err() == nil {
			log.Error().Err(err).Msg("retention failed")
		}
		snapshotLimiter(ctx, db, lim, log)
		if err := RotateBackups(backups, keepBackups); err != nil {
			log.Warn().Err(err).Msg("backup rotation failed")
		}
	}
	hourly()
	minute := time.NewTicker(time.Minute)
	defer minute.Stop()
	hour := time.NewTicker(time.Hour)
	defer hour.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-minute.C:
			hub.Sweep()
			pipe.ReleaseHeld(ctx)
			lim.Gc()
			api.TickQuiet(ctx)  // quiet hours opened or closed: tell the UI and the tray
			api.TickReport(ctx) // the owner's end-of-day summary, if on
		case <-hour.C:
			hourly()
		}
	}
}

// clientManager edits AI client configs for the current user (nil when the home directory
// is unknown: /api/clients then answers 503).
func clientManager(log zerolog.Logger) *clients.Manager {
	env, err := clients.DefaultEnv()
	if err != nil {
		log.Warn().Err(err).Msg("client detection disabled")
		return nil
	}
	return &clients.Manager{Env: env}
}
