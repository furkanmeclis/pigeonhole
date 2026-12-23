package transcribe

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/rs/zerolog"
	"go.mau.fi/whatsmeow/types"

	"github.com/furkanmeclis/pigeonhole/sidecar/internal/model"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/store"
)

// ProcessingNote is the English note on the monitor event of a message being transcribed.
const ProcessingNote = "Automatic transcription in progress, please wait for the transcript event."

const (
	queueCap   = 100
	maxWorkers = 4
	auditActor = "extension:transcribe"
)

// Errors of Enqueue.
var (
	ErrDisabled = errors.New("transcribe: transcription is off")
	ErrBusy     = errors.New("transcribe: queue is full")
	ErrNoMedia  = errors.New("transcribe: message has no audio or video")
)

// Deps are the Manager's collaborators.
type Deps struct {
	Store *store.DB
	Gate  interface {
		Canonical(context.Context, types.JID) (types.JID, bool)
		Projects(context.Context, types.JID) []string
	}
	Hub   interface{ Publish(model.Event, []string) }
	Media interface {
		DownloadMedia(ctx context.Context, ev model.Event, mediaDir string) (string, error)
	}
	MediaDir, Home string
	// Seconds returns the announced duration of a media message (wa.MediaSeconds).
	Seconds func(kind string, raw []byte) (int, bool)
	// Engine builds an engine for the configuration; a *JobError (tool_missing or
	// model_missing) when it cannot.
	Engine func(Config) (*Engine, error)
	// RefreshTools, if set, drops cached tool discovery (EngineFactory.Refresh). Called on
	// Start, on Reconfigure and by RefreshTools.
	RefreshTools func()
	// OnJobs, if set, is told the job counts whenever they change (tray, SSE).
	OnJobs func(running, queued int)
	Log    zerolog.Logger
	Now    func() time.Time // nil = time.Now
}

type jobKey struct{ chat, id string }

type queuedJob struct {
	key  jobKey
	kind string // audio | video
}

type runState struct {
	cancel   context.CancelFunc
	disabled bool // cancelled because the extension was switched off
}

// Manager queues transcription jobs for messages that passed the gate and were stored, runs
// them on a small worker pool and publishes the results to the chat's projects as of
// publish time.
type Manager struct {
	d Deps

	mu       sync.Mutex
	cond     *sync.Cond
	cfg      Config
	queue    []queuedJob
	reserved int
	inflight map[jobKey]bool // reserved, queued or running
	running  map[jobKey]*runState
	ctx      context.Context
	started  bool
	stopped  bool
	wg       sync.WaitGroup

	afterEngine func() // test seam: runs after the engine returns, before the result is handled
	beforeRun   func() // test seam: runs when a worker has taken a job, before run reads the config
}

// NewManager returns a stopped manager holding the stored configuration.
func NewManager(d Deps) *Manager {
	if d.Now == nil {
		d.Now = time.Now
	}
	m := &Manager{d: d, inflight: map[jobKey]bool{}, running: map[jobKey]*runState{}, ctx: context.Background()}
	m.cond = sync.NewCond(&m.mu)
	m.cfg = Load(context.Background(), d.Store)
	return m
}

func (m *Manager) config() Config {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.cfg
}

// Enabled reports whether transcription applies to a chat in projectIDs.
func (m *Manager) Enabled(projectIDs []string) bool { return m.config().Applies(projectIDs) }

// Jobs returns how many jobs are running and queued.
func (m *Manager) Jobs() (running, queued int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.running), len(m.queue)
}

func (m *Manager) notify() {
	if m.d.OnJobs != nil {
		m.d.OnJobs(m.Jobs())
	}
}

func mediaKind(ev model.Event, c Config) string {
	if ev.Media == nil || ev.Revoked {
		return ""
	}
	switch {
	case ev.Type == "audio" && (ev.Media.Kind == "audio" || ev.Media.Kind == "voice"):
		return "audio"
	case ev.Type == "video" && ev.Media.Kind == "video" && c.Video:
		return "video"
	}
	return ""
}

// Start removes temp dirs left by an earlier run, requeues pending transcripts (once each),
// and starts the workers. They stop when ctx is cancelled; Wait waits for them.
func (m *Manager) Start(ctx context.Context) {
	m.mu.Lock()
	if m.started {
		m.mu.Unlock()
		return
	}
	m.started = true
	m.ctx = ctx
	m.mu.Unlock()

	tmp := filepath.Join(m.d.Home, "tmp")
	if left, err := filepath.Glob(filepath.Join(tmp, "tx-*")); err == nil {
		for _, p := range left {
			os.RemoveAll(p)
		}
	}
	for _, dir := range []string{tmp, filepath.Join(m.d.Home, "models")} {
		if err := os.MkdirAll(dir, 0o700); err == nil {
			os.Chmod(dir, 0o700)
		}
	}

	m.RefreshTools()
	cfg := Load(ctx, m.d.Store)
	pending, err := m.d.Store.PendingTranscripts(ctx)
	if err != nil {
		m.d.Log.Warn().Err(err).Msg("transcribe: listing pending transcripts failed")
	}
	var drop []queuedJob
	var dropCode string
	m.mu.Lock()
	m.cfg = cfg
	for _, k := range pending {
		j := queuedJob{key: jobKey{k.Chat, k.ID}, kind: k.Kind}
		if m.inflight[j.key] {
			continue // already queued since NewManager
		}
		switch {
		case !cfg.Enabled:
			drop, dropCode = append(drop, j), CodeCancelled
		case len(m.queue)+m.reserved >= queueCap:
			drop, dropCode = append(drop, j), CodeBusy
		default:
			m.inflight[j.key] = true
			m.queue = append(m.queue, j)
		}
	}
	for i := 0; i < maxWorkers; i++ {
		m.wg.Add(1)
		go m.worker()
	}
	m.mu.Unlock()
	for _, j := range drop {
		m.finishQuiet(j.key, failed(dropCode))
	}
	go func() {
		<-ctx.Done()
		m.mu.Lock()
		m.stopped = true
		m.cond.Broadcast()
		m.mu.Unlock()
	}()
	m.notify()
}

// RefreshTools makes the next job look for whisper-cli and ffmpeg again (the owner pressed
// "Check again", or installed or moved a tool).
func (m *Manager) RefreshTools() {
	if m.d.RefreshTools != nil {
		m.d.RefreshTools()
	}
}

// Wait blocks until the workers have stopped (after Start's ctx is cancelled).
func (m *Manager) Wait() { m.wg.Wait() }

func failed(code string) model.Transcript {
	if code == CodeCancelled {
		return model.Transcript{Status: "cancelled", Error: code}
	}
	return model.Transcript{Status: "failed", Error: code}
}

// finishQuiet records a final state without a monitor event or audit row.
func (m *Manager) finishQuiet(k jobKey, t model.Transcript) {
	if err := m.d.Store.FinishTranscript(context.Background(), k.chat, k.id, t, "", m.d.Now()); err != nil && !errors.Is(err, store.ErrNotFound) {
		m.d.Log.Warn().Err(err).Msg("transcribe: storing job state failed")
	}
}

// Accept is the pipeline hook (wa.Enricher). For a live voice, audio or video message in a
// chat where the extension applies it stores a pending transcript and returns the processing
// note plus a start function that queues the job (called after the message is published).
// Otherwise it returns nil, nil.
func (m *Manager) Accept(ctx context.Context, ev model.Event, projects []string, live bool) (*model.Processing, func()) {
	cfg := m.config()
	if !live || !cfg.Applies(projects) {
		return nil, nil
	}
	kind := mediaKind(ev, cfg)
	if kind == "" {
		return nil, nil
	}
	key := jobKey{ev.Chat, ev.ID}
	if m.d.Seconds != nil {
		if s, ok := m.d.Seconds(ev.Media.Kind, ev.Media.Raw); ok && s > cfg.MaxSeconds {
			if created, err := m.d.Store.PutTranscriptPending(ctx, ev.Chat, ev.ID, kind, m.d.Now()); err == nil && created {
				m.finishQuiet(key, failed(CodeTooLong))
			}
			return nil, nil
		}
	}
	m.mu.Lock()
	if m.inflight[key] {
		m.mu.Unlock()
		return nil, nil
	}
	full := len(m.queue)+m.reserved >= queueCap
	if !full {
		m.reserved++
		m.inflight[key] = true
	}
	m.mu.Unlock()
	created, err := m.d.Store.PutTranscriptPending(ctx, ev.Chat, ev.ID, kind, m.d.Now())
	if err != nil || !created || full {
		if !full {
			m.unreserve(key)
		}
		if err == nil && created { // full
			m.finishQuiet(key, failed(CodeBusy))
		}
		return nil, nil
	}
	return &model.Processing{Status: "pending", Kind: "transcript", Note: ProcessingNote},
		func() { m.push(queuedJob{key: key, kind: kind}) }
}

func (m *Manager) unreserve(k jobKey) {
	m.mu.Lock()
	m.reserved--
	delete(m.inflight, k)
	m.mu.Unlock()
}

// push moves a reserved job into the queue (or cancels it if the extension went off).
func (m *Manager) push(j queuedJob) {
	m.mu.Lock()
	m.reserved--
	if !m.cfg.Enabled {
		delete(m.inflight, j.key)
		m.mu.Unlock()
		m.finishQuiet(j.key, failed(CodeCancelled))
		return
	}
	m.queue = append(m.queue, j)
	m.cond.Signal()
	m.mu.Unlock()
	m.notify()
}

// Enqueue queues (re-)transcription of a stored message on request (the transcribe tool).
// The caller has checked the agent may see the chat and that the extension applies to it.
// A job already queued or running is not queued twice.
func (m *Manager) Enqueue(ctx context.Context, chat, id string) error {
	cfg := m.config()
	if !cfg.Enabled {
		return ErrDisabled
	}
	ev, err := m.d.Store.MessageInChat(ctx, chat, id)
	if err != nil {
		return err
	}
	if ev.Revoked {
		return store.ErrNotFound
	}
	kind := mediaKind(ev, cfg)
	if kind == "" {
		if ev.Type == "video" && !cfg.Video {
			return ErrDisabled
		}
		return ErrNoMedia
	}
	key := jobKey{chat, id}
	m.mu.Lock()
	if m.inflight[key] {
		m.mu.Unlock()
		return nil
	}
	if len(m.queue)+m.reserved >= queueCap {
		m.mu.Unlock()
		return ErrBusy
	}
	m.reserved++
	m.inflight[key] = true
	m.mu.Unlock()
	if err := m.d.Store.SetTranscriptPending(ctx, chat, id, kind, m.d.Now()); err != nil {
		m.unreserve(key)
		return err
	}
	m.push(queuedJob{key: key, kind: kind})
	return nil
}

// Reconfigure applies a new configuration. Switched off, queued jobs are recorded as
// cancelled (no monitor event) and running ones are cancelled.
func (m *Manager) Reconfigure(c Config) {
	m.RefreshTools()
	m.mu.Lock()
	m.cfg = c
	var dropped []queuedJob
	if !c.Enabled {
		dropped, m.queue = m.queue, nil
		for _, j := range dropped {
			delete(m.inflight, j.key)
		}
		for _, rs := range m.running {
			rs.disabled = true
			rs.cancel()
		}
	}
	m.cond.Broadcast()
	m.mu.Unlock()
	for _, j := range dropped {
		m.finishQuiet(j.key, failed(CodeCancelled))
	}
	m.notify()
}

func (m *Manager) worker() {
	defer m.wg.Done()
	for {
		m.mu.Lock()
		for !m.stopped && (len(m.queue) == 0 || len(m.running) >= m.cfg.Concurrency) {
			m.cond.Wait()
		}
		if m.stopped {
			m.mu.Unlock()
			return
		}
		j := m.queue[0]
		m.queue = m.queue[1:]
		jctx, cancel := context.WithCancel(m.ctx)
		rs := &runState{cancel: cancel}
		m.running[j.key] = rs
		m.mu.Unlock()
		m.notify()

		if m.beforeRun != nil {
			m.beforeRun()
		}
		m.run(jctx, j, rs)
		cancel()

		m.mu.Lock()
		delete(m.running, j.key)
		delete(m.inflight, j.key)
		m.cond.Broadcast()
		m.mu.Unlock()
		m.notify()
	}
}

func (m *Manager) shuttingDown() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.ctx.Err() != nil
}

// runConfig reads the configuration and whether this run was cancelled by switching the
// extension off, together: Reconfigure changes both in one critical section, so a run that
// sees the extension off always knows it was cancelled rather than skipped.
func (m *Manager) runConfig(rs *runState) (Config, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.cfg, rs.disabled
}

func (m *Manager) wasDisabled(rs *runState) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return rs.disabled
}

// run processes one job. Nothing is published unless the message still exists, is not
// revoked, and its chat is in at least one project at publish time.
func (m *Manager) run(ctx context.Context, j queuedJob, rs *runState) {
	db := context.Background()
	chat, id := j.key.chat, j.key.id
	ev, err := m.d.Store.MessageInChat(db, chat, id)
	if err != nil || ev.Revoked {
		m.deleteTranscript(chat, id)
		return
	}
	cfg, disabled := m.runConfig(rs)
	if disabled { // switched off after the job was taken, before it started
		t := failed(CodeCancelled)
		if err := m.d.Store.FinishTranscript(db, chat, id, t, "", m.d.Now()); err == nil {
			m.audit(chat, id, j.kind, cfg, t, 0, "cancelled", CodeCancelled)
		}
		return
	}
	// Re-check membership and selection before any download: the chat may have left every
	// project, or the project may have been deselected, since the job was queued (or since
	// the previous run, for a requeued job).
	if projects := m.projectsOf(chat); len(projects) == 0 {
		m.deleteTranscript(chat, id)
		m.audit(chat, id, j.kind, cfg, model.Transcript{}, 0, "skipped", "not_in_project")
		return
	} else if !cfg.Applies(projects) {
		m.deleteTranscript(chat, id)
		m.audit(chat, id, j.kind, cfg, model.Transcript{}, 0, "skipped", "not_enabled")
		return
	}
	began := m.d.Now()
	t, kfDir := m.transcribe(ctx, ev, j.kind, cfg)
	if m.afterEngine != nil {
		m.afterEngine()
	}
	if m.shuttingDown() {
		m.removeKeyframes(kfDir) // the requeued run writes them again
		return                   // stays pending; requeued on the next start
	}
	if m.wasDisabled(rs) {
		t = failed(CodeCancelled)
	}
	ms := m.d.Now().Sub(began).Milliseconds()
	if err := m.d.Store.FinishTranscript(db, chat, id, t, kfDir, m.d.Now()); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			m.audit(chat, id, j.kind, cfg, t, ms, "skipped", "revoked")
			return
		}
		m.d.Log.Error().Err(err).Msg("transcribe: storing transcript failed")
		return
	}
	if t.Status == "cancelled" {
		m.audit(chat, id, j.kind, cfg, t, ms, "cancelled", CodeCancelled)
		return
	}
	if cur, err := m.d.Store.MessageInChat(db, chat, id); err != nil || cur.Revoked {
		m.deleteTranscript(chat, id)
		m.audit(chat, id, j.kind, cfg, t, ms, "skipped", "revoked")
		return
	}
	projects := m.projectsOf(chat)
	if len(projects) == 0 {
		m.deleteTranscript(chat, id)
		m.audit(chat, id, j.kind, cfg, t, ms, "skipped", "not_in_project")
		return
	}
	out := model.Event{ID: id, Chat: chat, Sender: ev.Sender, SenderName: ev.SenderName, ChatName: ev.ChatName,
		FromMe: ev.FromMe, TS: m.d.Now(), Type: "transcript", Transcript: &t}
	result, reason := "ok", ""
	if t.Status != "done" {
		out.Type, result, reason = "transcript_failed", "error", t.Error
	}
	m.d.Hub.Publish(out, projects)
	m.audit(chat, id, j.kind, cfg, t, ms, result, reason)
}

// removeKeyframes deletes a keyframe dir, only if it lies strictly inside the media dir.
func (m *Manager) removeKeyframes(dir string) {
	if dir == "" || m.d.MediaDir == "" {
		return
	}
	root, err1 := filepath.Abs(m.d.MediaDir)
	abs, err2 := filepath.Abs(dir)
	if err1 != nil || err2 != nil {
		return
	}
	rel, err := filepath.Rel(root, abs)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return
	}
	if err := os.RemoveAll(abs); err != nil {
		m.d.Log.Warn().Err(err).Msg("transcribe: removing keyframes failed")
	}
}

// projectsOf returns the projects the chat belongs to now (nil if none or unparsable).
func (m *Manager) projectsOf(chat string) []string {
	c, err := types.ParseJID(chat)
	if err != nil {
		return nil
	}
	return m.d.Gate.Projects(context.Background(), c)
}

func (m *Manager) deleteTranscript(chat, id string) {
	if err := m.d.Store.DeleteTranscript(context.Background(), chat, id); err != nil {
		m.d.Log.Warn().Err(err).Msg("transcribe: deleting transcript failed")
	}
}

// transcribe runs the engine; failures come back as a failed/cancelled transcript.
func (m *Manager) transcribe(ctx context.Context, ev model.Event, kind string, cfg Config) (model.Transcript, string) {
	fail := func(err error) (model.Transcript, string) {
		var je *JobError
		code := CodeToolMissing
		if errors.As(err, &je) {
			code = je.Code
		}
		t := failed(code)
		t.Model = cfg.Model
		return t, ""
	}
	if m.d.Engine == nil {
		return fail(&JobError{Code: CodeToolMissing})
	}
	eng, err := m.d.Engine(cfg)
	if err != nil {
		return fail(err)
	}
	path := ""
	if ev.Media != nil {
		path = ev.Media.Path
	}
	if path == "" {
		if m.d.Media == nil {
			return fail(&JobError{Code: CodeDownloadFailed})
		}
		if path, err = m.d.Media.DownloadMedia(ctx, ev, m.d.MediaDir); err != nil {
			if ctx.Err() != nil {
				return fail(&JobError{Code: CodeCancelled, Err: err})
			}
			return fail(&JobError{Code: CodeDownloadFailed, Err: err})
		}
	}
	job := Job{Input: path, Kind: kind, Language: cfg.Language, MaxSeconds: cfg.MaxSeconds}
	kfDir := ""
	if kind == "video" && cfg.Keyframes {
		kfDir = filepath.Join(m.d.MediaDir, sanitizeName(ev.Chat), sanitizeName(ev.ID)+".kf")
		job.Keyframes, job.KeyframeEveryS, job.KeyframeDir = true, cfg.KeyframeEveryS, kfDir
	}
	t, err := eng.Transcribe(ctx, job)
	if err != nil {
		m.removeKeyframes(kfDir)
		return fail(err)
	}
	if len(t.Keyframes) == 0 && kfDir != "" {
		m.removeKeyframes(kfDir)
		kfDir = ""
	}
	return t, kfDir
}

// audit writes one row per run; never transcript text.
func (m *Manager) audit(chat, id, kind string, cfg Config, t model.Transcript, ms int64, result, reason string) {
	modelID := t.Model
	if modelID == "" {
		modelID = cfg.Model
	}
	detail := fmt.Sprintf("message=%s; kind=%s; model=%s; duration_s=%d; ms=%d", id, kind, modelID, int(t.DurationS+0.5), ms)
	if reason != "" {
		detail += "; reason=" + reason
	}
	if err := m.d.Store.Audit(context.Background(), store.Entry{Actor: auditActor, Action: "transcribe.run", Target: chat,
		Result: result, Detail: detail}); err != nil {
		m.d.Log.Warn().Err(err).Msg("transcribe: audit failed")
	}
}

// sanitizeName maps s to a safe single path component (same rule as wa.SanitizeName):
// bytes outside [A-Za-z0-9._@-] become '_', at most 128 bytes, "", "." and ".." become "_".
func sanitizeName(s string) string {
	b := []byte(s)
	if len(b) > 128 {
		b = b[:128]
	}
	for i, ch := range b {
		if !(ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' || ch >= '0' && ch <= '9' || ch == '.' || ch == '_' || ch == '@' || ch == '-') {
			b[i] = '_'
		}
	}
	out := string(b)
	if out == "" || out == "." || out == ".." {
		return "_"
	}
	return out
}

// EngineFactory is the production Deps.Engine: it builds engines from the configured tool
// paths and model. Tool discovery (which runs the binaries to probe them) is cached per
// configured paths until Refresh, so jobs do not probe the tools every time.
type EngineFactory struct {
	r         Runner
	modelsDir string
	discover  func(whisperPath, ffmpegPath string) Discovery

	mu     sync.Mutex
	key    [2]string
	cached *Discovery
}

// NewEngineFactory returns a factory for whisper-cli and ffmpeg (configured paths first) and
// the model in modelsDir, or the custom model file.
func NewEngineFactory(r Runner, modelsDir string) *EngineFactory {
	return &EngineFactory{r: r, modelsDir: modelsDir, discover: func(w, f string) Discovery {
		return Discover(context.Background(), r, w, f)
	}}
}

// Engine builds an engine for c; a *JobError (tool_missing or model_missing) when it cannot.
func (f *EngineFactory) Engine(c Config) (*Engine, error) {
	return EngineFor(f.r, f.modelsDir, f.tools(c), c)
}

func (f *EngineFactory) tools(c Config) Discovery {
	key := [2]string{c.WhisperPath, c.FFmpegPath}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.cached == nil || f.key != key {
		d := f.discover(c.WhisperPath, c.FFmpegPath)
		f.cached, f.key = &d, key
	}
	return *f.cached
}

// Refresh drops the cached discovery; the next job looks for the tools again.
func (f *EngineFactory) Refresh() {
	f.mu.Lock()
	f.cached = nil
	f.mu.Unlock()
}

// ModelFile returns the model file configuration c uses, if it is ready: a downloaded and
// verified catalog model in modelsDir, or a custom model file that passes CheckCustomModel.
func ModelFile(modelsDir string, c Config) (string, bool) {
	if c.Model == "custom" {
		return c.ModelPath, CheckCustomModel(c.ModelPath) == nil
	}
	mi, ok := ModelByID(c.Model)
	if !ok || !Present(modelsDir, mi) {
		return "", false
	}
	return ModelPath(modelsDir, mi), true
}

// EngineFor builds an engine from a discovery result; a *JobError (tool_missing or
// model_missing) when something is missing.
func EngineFor(r Runner, modelsDir string, d Discovery, c Config) (*Engine, error) {
	if !d.Whisper.Found || !d.FFmpeg.Found {
		return nil, &JobError{Code: CodeToolMissing}
	}
	path, ok := ModelFile(modelsDir, c)
	if !ok {
		return nil, &JobError{Code: CodeModelMissing}
	}
	return &Engine{Runner: r, Whisper: d.Whisper.Path, FFmpeg: d.FFmpeg.Path, Model: path, ModelID: c.Model}, nil
}
