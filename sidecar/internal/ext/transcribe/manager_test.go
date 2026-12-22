package transcribe

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"go.mau.fi/whatsmeow/types"

	"github.com/furkanmeclis/pigeonhole/sidecar/internal/gate"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/model"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/monitor"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/store"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/wa"
)

// Compile-time: the production pieces fit the manager and the pipeline hook.
var (
	_ wa.Enricher = (*Manager)(nil)
	_             = Deps{Gate: (*gate.Gate)(nil), Hub: (*monitor.Hub)(nil), Media: (*wa.Client)(nil), Seconds: wa.MediaSeconds}
)

const mchat = "905551112233@s.whatsapp.net"

type mGate struct {
	mu       sync.Mutex
	projects []string
}

func (g *mGate) Canonical(_ context.Context, j types.JID) (types.JID, bool) { return j, true }
func (g *mGate) Projects(_ context.Context, _ types.JID) []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]string(nil), g.projects...)
}
func (g *mGate) set(p ...string) { g.mu.Lock(); g.projects = p; g.mu.Unlock() }

type mPub struct {
	ev       model.Event
	projects []string
}

type mHub struct {
	mu   sync.Mutex
	pubs []mPub
	ch   chan mPub
}

func (h *mHub) Publish(ev model.Event, ps []string) {
	h.mu.Lock()
	h.pubs = append(h.pubs, mPub{ev, ps})
	h.mu.Unlock()
	h.ch <- mPub{ev, ps}
}

func (h *mHub) all() []mPub {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]mPub(nil), h.pubs...)
}

type mMedia struct{ dir string }

func (m mMedia) DownloadMedia(_ context.Context, ev model.Event, mediaDir string) (string, error) {
	p := filepath.Join(mediaDir, sanitizeName(ev.Chat), sanitizeName(ev.ID)+".ogg")
	os.MkdirAll(filepath.Dir(p), 0o700)
	return p, os.WriteFile(p, []byte("ogg"), 0o600)
}

type menv struct {
	db    *store.DB
	gate  *mGate
	hub   *mHub
	home  string
	media string
	deps  Deps
	jobs  [][2]int
	jobMu sync.Mutex
}

func newMEnv(t *testing.T, cfg *Config) *menv {
	t.Helper()
	// The engine's test doubles are shell scripts; fake would skip from a worker goroutine.
	if runtime.GOOS == "windows" {
		t.Skip("the test doubles are shell scripts")
	}
	dir := t.TempDir()
	db, err := store.Open(ctx, filepath.Join(dir, "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if cfg != nil {
		if err := Save(ctx, db, *cfg); err != nil {
			t.Fatal(err)
		}
	}
	e := &menv{db: db, gate: &mGate{projects: []string{"p1"}}, hub: &mHub{ch: make(chan mPub, 100)}, home: dir, media: filepath.Join(dir, "media")}
	r := Runner{Home: dir}
	e.deps = Deps{Store: db, Gate: e.gate, Hub: e.hub, Media: mMedia{}, MediaDir: e.media, Home: dir,
		Seconds: func(_ string, raw []byte) (int, bool) {
			n, err := strconv.Atoi(string(raw))
			return n, err == nil
		},
		Engine: func(c Config) (*Engine, error) {
			return &Engine{Runner: r, Whisper: fake(t, "fake-whisper-cli"), FFmpeg: fake(t, "fake-ffmpeg"), Model: "/m/ggml-base.bin", ModelID: c.Model}, nil
		},
		OnJobs: func(r, q int) { e.jobMu.Lock(); e.jobs = append(e.jobs, [2]int{r, q}); e.jobMu.Unlock() },
		Log:    zerolog.Nop()}
	return e
}

func onCfg() *Config {
	c := Default()
	c.Enabled, c.Model = true, "base"
	return &c
}

func (e *menv) start(t *testing.T, m *Manager) {
	t.Helper()
	c, cancel := context.WithCancel(ctx)
	m.Start(c)
	t.Cleanup(func() { cancel(); m.Wait() })
}

func (e *menv) voice(t *testing.T, id string, secs string) model.Event {
	t.Helper()
	ev := model.Event{ID: id, Chat: mchat, Sender: mchat, TS: time.Now(), Type: "audio",
		Media: &model.Media{Kind: "voice", Mime: "audio/ogg", Size: 10, Raw: []byte(secs)}}
	if err := e.db.SaveMessage(ctx, ev); err != nil {
		t.Fatal(err)
	}
	return ev
}

func (e *menv) next(t *testing.T) mPub {
	t.Helper()
	select {
	case p := <-e.hub.ch:
		return p
	case <-time.After(10 * time.Second):
		t.Fatal("no event")
	}
	return mPub{}
}

func waitIdle(t *testing.T, m *Manager) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		r, q := m.Jobs()
		if r == 0 && q == 0 {
			time.Sleep(50 * time.Millisecond) // let a worker that just finished publish
			if r, q = m.Jobs(); r == 0 && q == 0 {
				return
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("not idle: %d running, %d queued", r, q)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func (e *menv) status(t *testing.T, id string) string {
	t.Helper()
	var s string
	if err := e.db.R.QueryRow(`SELECT status FROM transcripts WHERE chat_jid=? AND id=?`, mchat, id).Scan(&s); err != nil {
		return "none"
	}
	return s
}

func (e *menv) audits(t *testing.T) []store.Entry {
	t.Helper()
	a, err := e.db.ListAudit(ctx, store.AuditFilter{Action: "transcribe.run"})
	if err != nil {
		t.Fatal(err)
	}
	return a
}

// accept runs the hook like the pipeline does: publish (with the note), then start.
func (e *menv) accept(t *testing.T, m *Manager, ev model.Event) *model.Processing {
	t.Helper()
	proc, start := m.Accept(ctx, ev, []string{"p1"}, true)
	if proc != nil {
		cp := ev
		cp.Processing = proc
		e.hub.Publish(cp, []string{"p1"})
	}
	if start != nil {
		start()
	}
	return proc
}

func TestManager_VoiceEndToEnd(t *testing.T) {
	e := newMEnv(t, onCfg())
	m := NewManager(e.deps)
	e.start(t, m)
	ev := e.voice(t, "V1", "5")
	if proc := e.accept(t, m, ev); proc == nil || proc.Note != ProcessingNote || proc.Status != "pending" || proc.Kind != "transcript" {
		t.Fatalf("proc %+v", proc)
	}
	first := e.next(t)
	if first.ev.Processing == nil || first.ev.Transcript != nil {
		t.Fatalf("first %+v", first.ev)
	}
	p := e.next(t)
	if p.ev.Type != "transcript" || p.ev.ID != "V1" || p.ev.Chat != mchat || p.ev.Processing != nil || p.ev.Transcript == nil ||
		p.ev.Transcript.Text != "Merhaba dünya" || p.ev.Transcript.Status != "done" || len(p.projects) != 1 || p.projects[0] != "p1" {
		t.Fatalf("%+v %+v", p.ev, p.ev.Transcript)
	}
	tr, ok, _ := e.db.Transcript(ctx, mchat, "V1")
	if !ok || tr.Text != "Merhaba dünya" {
		t.Fatalf("stored %+v", tr)
	}
	waitIdle(t, m)
	a := e.audits(t)
	if len(a) != 1 || a[0].Actor != "extension:transcribe" || a[0].Result != "ok" || a[0].Target != mchat {
		t.Fatalf("audit %+v", a)
	}
	for _, s := range []string{"Merhaba", "dünya"} {
		if strings.Contains(a[0].Detail, s) {
			t.Fatalf("audit leaks text: %q", a[0].Detail)
		}
	}
	if !strings.Contains(a[0].Detail, "message=V1; kind=audio; model=base") {
		t.Fatalf("detail %q", a[0].Detail)
	}
}

func TestManager_OffByDefault(t *testing.T) {
	e := newMEnv(t, nil)
	m := NewManager(e.deps)
	e.start(t, m)
	ev := e.voice(t, "V1", "5")
	if proc, start := m.Accept(ctx, ev, []string{"p1"}, true); proc != nil || start != nil {
		t.Fatal("must be off")
	}
	if e.status(t, "V1") != "none" || m.Enabled([]string{"p1"}) {
		t.Fatal("row created while off")
	}
}

func TestManager_NotLiveOrNotAudioIgnored(t *testing.T) {
	e := newMEnv(t, onCfg())
	m := NewManager(e.deps)
	ev := e.voice(t, "V1", "5")
	if proc, _ := m.Accept(ctx, ev, []string{"p1"}, false); proc != nil {
		t.Fatal("history message accepted")
	}
	img := model.Event{ID: "I1", Chat: mchat, TS: time.Now(), Type: "image", Media: &model.Media{Kind: "image"}}
	e.db.SaveMessage(ctx, img)
	if proc, _ := m.Accept(ctx, img, []string{"p1"}, true); proc != nil {
		t.Fatal("image accepted")
	}
	if proc, _ := m.Accept(ctx, model.Event{ID: "V1", Chat: mchat, Type: "revoke", Revoked: true}, []string{"p1"}, true); proc != nil {
		t.Fatal("revoke accepted")
	}
	if e.status(t, "V1") != "none" || e.status(t, "I1") != "none" {
		t.Fatal("rows created")
	}
}

func TestManager_TooLongStoredSilently(t *testing.T) {
	e := newMEnv(t, onCfg())
	m := NewManager(e.deps)
	ev := e.voice(t, "V1", "700")
	if proc, start := m.Accept(ctx, ev, []string{"p1"}, true); proc != nil || start != nil {
		t.Fatal("too long accepted")
	}
	tr, ok, _ := e.db.Transcript(ctx, mchat, "V1")
	if !ok || tr.Status != "failed" || tr.Error != "too_long" {
		t.Fatalf("%+v", tr)
	}
}

func TestManager_ProjectNotSelected(t *testing.T) {
	c := onCfg()
	c.Projects = []string{"p2"}
	e := newMEnv(t, c)
	m := NewManager(e.deps)
	if proc, _ := m.Accept(ctx, e.voice(t, "V1", "5"), []string{"p1"}, true); proc != nil {
		t.Fatal("accepted for unselected project")
	}
	if e.status(t, "V1") != "none" {
		t.Fatal("row created")
	}
}

func TestManager_ToolMissingFails(t *testing.T) {
	e := newMEnv(t, onCfg())
	e.deps.Engine = func(Config) (*Engine, error) { return nil, &JobError{Code: CodeToolMissing} }
	m := NewManager(e.deps)
	e.start(t, m)
	e.accept(t, m, e.voice(t, "V1", "5"))
	e.next(t) // pending
	p := e.next(t)
	if p.ev.Type != "transcript_failed" || p.ev.Transcript == nil || p.ev.Transcript.Error != "tool_missing" || p.ev.Transcript.Status != "failed" {
		t.Fatalf("%+v", p.ev)
	}
	waitIdle(t, m)
	if a := e.audits(t); len(a) != 1 || a[0].Result != "error" || !strings.Contains(a[0].Detail, "reason=tool_missing") {
		t.Fatalf("audit %+v", a)
	}
	h, _ := e.db.History(ctx, mchat, time.Time{}, 10)
	if len(h) != 1 || h[0].ID != "V1" || h[0].Transcript == nil || h[0].Transcript.Error != "tool_missing" {
		t.Fatalf("history %+v", h)
	}
}

func TestManager_RevokedBeforeRunSkips(t *testing.T) {
	e := newMEnv(t, onCfg())
	m := NewManager(e.deps)
	e.accept(t, m, e.voice(t, "V1", "5")) // queued, workers not started yet
	e.next(t)                             // pending note
	if err := e.db.SaveMessage(ctx, model.Event{ID: "V1", Chat: mchat, Sender: mchat, TS: time.Now(), Type: "revoke", Revoked: true}); err != nil {
		t.Fatal(err)
	}
	e.start(t, m)
	waitIdle(t, m)
	if pubs := e.hub.all(); len(pubs) != 1 {
		t.Fatalf("published after revoke: %+v", pubs)
	}
	if e.status(t, "V1") != "none" {
		t.Fatal("row must be gone")
	}
	if _, err := os.Stat(filepath.Join(e.home, "whisper-ran")); !os.IsNotExist(err) {
		t.Fatal("revoked message was transcribed")
	}
}

func TestManager_RevokedWhileRunningDropsResult(t *testing.T) {
	e := newMEnv(t, onCfg())
	fakeEnv(t, e.home, "whisper-cli", "FAKE_SLEEP=1\n")
	m := NewManager(e.deps)
	e.start(t, m)
	e.accept(t, m, e.voice(t, "V1", "5"))
	e.next(t)
	waitRunning(t, m, 1)
	e.db.SaveMessage(ctx, model.Event{ID: "V1", Chat: mchat, Sender: mchat, TS: time.Now(), Type: "revoke", Revoked: true})
	waitIdle(t, m)
	if pubs := e.hub.all(); len(pubs) != 1 {
		t.Fatalf("published after revoke: %+v", pubs)
	}
	if e.status(t, "V1") != "none" {
		t.Fatal("row must be gone")
	}
}

func waitRunning(t *testing.T, m *Manager, n int) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		if r, _ := m.Jobs(); r == n {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("job did not start")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestManager_MembershipLostDropsResult(t *testing.T) {
	e := newMEnv(t, onCfg())
	m := NewManager(e.deps)
	e.accept(t, m, e.voice(t, "V1", "5"))
	e.next(t)
	e.gate.set() // chat removed from every project before the result is published
	e.start(t, m)
	waitIdle(t, m)
	if pubs := e.hub.all(); len(pubs) != 1 {
		t.Fatalf("published to lost project: %+v", pubs)
	}
	if e.status(t, "V1") != "none" {
		t.Fatal("transcript must be discarded")
	}
}

func TestManager_PublishesToProjectsAtPublishTime(t *testing.T) {
	e := newMEnv(t, onCfg())
	m := NewManager(e.deps)
	e.accept(t, m, e.voice(t, "V1", "5")) // accepted for p1
	e.next(t)
	e.gate.set("p3") // moved to another project meanwhile
	e.start(t, m)
	p := e.next(t)
	if p.ev.Type != "transcript" || len(p.projects) != 1 || p.projects[0] != "p3" {
		t.Fatalf("%+v", p)
	}
}

func TestManager_RequeuesPendingOnStart(t *testing.T) {
	e := newMEnv(t, onCfg())
	e.voice(t, "V1", "5")
	if _, err := e.db.PutTranscriptPending(ctx, mchat, "V1", "audio", time.Now()); err != nil {
		t.Fatal(err)
	}
	// a leftover temp dir from a crash is removed on start
	stale := filepath.Join(e.home, "tmp", "tx-stale")
	os.MkdirAll(stale, 0o700)
	m := NewManager(e.deps)
	e.start(t, m)
	m.Start(ctx) // a second Start is a no-op
	p := e.next(t)
	if p.ev.Type != "transcript" || p.ev.ID != "V1" {
		t.Fatalf("%+v", p.ev)
	}
	waitIdle(t, m)
	if n := len(e.hub.all()); n != 1 {
		t.Fatalf("%d events", n)
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatal("stale temp dir kept")
	}
	for _, d := range []string{"tmp", "models"} {
		if fi, err := os.Stat(filepath.Join(e.home, d)); err != nil || (runtime.GOOS != "windows" && fi.Mode().Perm() != 0o700) {
			t.Fatalf("%s: %v %v", d, fi, err)
		}
	}
}

func TestManager_PendingCancelledWhenOffOnStart(t *testing.T) {
	e := newMEnv(t, nil)
	e.voice(t, "V1", "5")
	e.db.PutTranscriptPending(ctx, mchat, "V1", "audio", time.Now())
	m := NewManager(e.deps)
	e.start(t, m)
	waitIdle(t, m)
	if s := e.status(t, "V1"); s != "cancelled" || len(e.hub.all()) != 0 {
		t.Fatalf("status %s pubs %v", s, e.hub.all())
	}
}

func TestManager_InterruptedJobStaysPending(t *testing.T) {
	e := newMEnv(t, onCfg())
	fakeEnv(t, e.home, "whisper-cli", "FAKE_SLEEP=5\n")
	m := NewManager(e.deps)
	c, cancel := context.WithCancel(ctx)
	m.Start(c)
	e.accept(t, m, e.voice(t, "V1", "5"))
	e.next(t)
	waitRunning(t, m, 1)
	cancel() // sidecar shutting down
	m.Wait()
	if s := e.status(t, "V1"); s != "pending" || len(e.hub.all()) != 1 {
		t.Fatalf("status %s pubs %d", s, len(e.hub.all()))
	}
}

func TestManager_DisableCancelsQueued(t *testing.T) {
	e := newMEnv(t, onCfg())
	fakeEnv(t, e.home, "whisper-cli", "FAKE_SLEEP=5\n")
	m := NewManager(e.deps)
	e.start(t, m)
	for _, id := range []string{"V1", "V2", "V3"} {
		e.accept(t, m, e.voice(t, id, "5"))
	}
	waitRunning(t, m, 1)
	if _, q := m.Jobs(); q != 2 {
		t.Fatalf("queued %d", q)
	}
	off := *onCfg()
	off.Enabled = false
	start := time.Now()
	m.Reconfigure(off)
	waitIdle(t, m)
	if time.Since(start) > 4*time.Second {
		t.Fatal("running job was not cancelled")
	}
	for _, id := range []string{"V1", "V2", "V3"} {
		if s := e.status(t, id); s != "cancelled" {
			t.Fatalf("%s: %s", id, s)
		}
	}
	if n := len(e.hub.all()); n != 3 { // only the three pending notes
		t.Fatalf("%d events: %+v", n, e.hub.all())
	}
	if a := e.audits(t); len(a) != 1 || a[0].Result != "cancelled" {
		t.Fatalf("audit %+v", a)
	}
	// accepted while off: nothing
	if proc, _ := m.Accept(ctx, e.voice(t, "V4", "5"), []string{"p1"}, true); proc != nil {
		t.Fatal("accepted while off")
	}
	if err := m.Enqueue(ctx, mchat, "V1"); err != ErrDisabled {
		t.Fatalf("enqueue: %v", err)
	}
}

// The extension is switched off after a worker took a job but before the job read the
// configuration: the job is cancelled (not skipped), exactly like one cancelled mid-run.
func TestManager_DisableBeforeRunCancels(t *testing.T) {
	e := newMEnv(t, onCfg())
	m := NewManager(e.deps)
	off := *onCfg()
	off.Enabled = false
	var once sync.Once
	m.beforeRun = func() { once.Do(func() { m.Reconfigure(off) }) }
	e.start(t, m)
	e.accept(t, m, e.voice(t, "V1", "5"))
	waitIdle(t, m)
	if s := e.status(t, "V1"); s != "cancelled" {
		t.Fatalf("status %s", s)
	}
	if a := e.audits(t); len(a) != 1 || a[0].Result != "cancelled" {
		t.Fatalf("audit %+v", a)
	}
	if n := len(e.hub.all()); n != 1 { // only the pending note
		t.Fatalf("%d events", n)
	}
}

func TestManager_DuplicateAcceptIgnored(t *testing.T) {
	e := newMEnv(t, onCfg())
	m := NewManager(e.deps)
	ev := e.voice(t, "V1", "5")
	if e.accept(t, m, ev) == nil {
		t.Fatal("first not accepted")
	}
	if e.accept(t, m, ev) != nil {
		t.Fatal("re-delivery accepted while queued")
	}
	e.start(t, m)
	waitIdle(t, m)
	if e.accept(t, m, ev) != nil {
		t.Fatal("re-delivery accepted after done")
	}
	waitIdle(t, m)
	n := 0
	for _, p := range e.hub.all() {
		if p.ev.Type == "transcript" {
			n++
		}
	}
	if n != 1 || len(e.hub.all()) != 2 {
		t.Fatalf("events %+v", e.hub.all())
	}
}

func TestManager_EnqueueRetranscribes(t *testing.T) {
	e := newMEnv(t, onCfg())
	m := NewManager(e.deps)
	e.start(t, m)
	e.accept(t, m, e.voice(t, "V1", "5"))
	e.next(t)
	e.next(t)
	waitIdle(t, m)
	if err := m.Enqueue(ctx, mchat, "V1"); err != nil {
		t.Fatal(err)
	}
	p := e.next(t)
	if p.ev.Type != "transcript" || p.ev.Processing != nil {
		t.Fatalf("%+v", p.ev)
	}
	img := model.Event{ID: "I1", Chat: mchat, TS: time.Now(), Type: "image", Media: &model.Media{Kind: "image"}}
	e.db.SaveMessage(ctx, img)
	if err := m.Enqueue(ctx, mchat, "I1"); err != ErrNoMedia {
		t.Fatalf("image: %v", err)
	}
	if err := m.Enqueue(ctx, mchat, "nope"); err != store.ErrNotFound {
		t.Fatalf("missing: %v", err)
	}
}

func TestManager_VideoKeyframesInsideMedia(t *testing.T) {
	c := onCfg()
	c.Keyframes = true
	e := newMEnv(t, c)
	m := NewManager(e.deps)
	e.start(t, m)
	ev := model.Event{ID: "VID", Chat: mchat, Sender: mchat, TS: time.Now(), Type: "video", Media: &model.Media{Kind: "video", Raw: []byte("5")}}
	e.db.SaveMessage(ctx, ev)
	e.accept(t, m, ev)
	e.next(t)
	p := e.next(t)
	if p.ev.Type != "transcript" || len(p.ev.Transcript.Keyframes) != 3 || len(p.ev.Transcript.Segments) == 0 {
		t.Fatalf("%+v", p.ev.Transcript)
	}
	kf := filepath.Join(e.media, sanitizeName(mchat), "VID.kf")
	if es, _ := os.ReadDir(kf); len(es) != 3 {
		t.Fatalf("keyframes %v", es)
	}
	// revoke removes them
	e.db.SaveMessage(ctx, model.Event{ID: "VID", Chat: mchat, Sender: mchat, TS: time.Now(), Type: "revoke", Revoked: true})
	if _, err := os.Stat(kf); !os.IsNotExist(err) {
		t.Fatal("keyframes kept after revoke")
	}
}

func TestManager_JobsCounterCallsOnJobs(t *testing.T) {
	e := newMEnv(t, onCfg())
	m := NewManager(e.deps)
	e.start(t, m)
	e.accept(t, m, e.voice(t, "V1", "5"))
	e.next(t)
	e.next(t)
	waitIdle(t, m)
	e.jobMu.Lock()
	defer e.jobMu.Unlock()
	sawBusy := false
	for _, j := range e.jobs {
		if j[0]+j[1] > 0 {
			sawBusy = true
		}
	}
	if !sawBusy || e.jobs[len(e.jobs)-1] != [2]int{0, 0} {
		t.Fatalf("jobs %v", e.jobs)
	}
}

func TestEngineFactory_MissingParts(t *testing.T) {
	withSearch(t, nil, nil)
	home := fakeHome(t)
	f := NewEngineFactory(Runner{Home: home}, filepath.Join(home, "models")).Engine
	c := Default()
	if _, err := f(c); jobCode(err) != CodeToolMissing {
		t.Fatalf("%v", err)
	}
	c.WhisperPath, c.FFmpegPath = fake(t, "fake-whisper-cli"), fake(t, "fake-ffmpeg")
	c.Model = "base"
	if _, err := f(c); jobCode(err) != CodeModelMissing {
		t.Fatalf("%v", err)
	}
	mp := filepath.Join(home, "custom.bin")
	b := make([]byte, 1<<20)
	copy(b, "lmgg")
	os.WriteFile(mp, b, 0o600)
	c.Model, c.ModelPath = "custom", mp
	eng, err := f(c)
	if err != nil || eng.Model != mp || eng.ModelID != "custom" || eng.Whisper != c.WhisperPath {
		t.Fatalf("%+v %v", eng, err)
	}
}

type countMedia struct{ n atomic.Int32 }

func (c *countMedia) DownloadMedia(cx context.Context, ev model.Event, dir string) (string, error) {
	c.n.Add(1)
	return mMedia{}.DownloadMedia(cx, ev, dir)
}

// countingEngine wraps the env's engine factory and counts how often a job reaches it.
func (e *menv) countingEngine() *atomic.Int32 {
	var n atomic.Int32
	inner := e.deps.Engine
	e.deps.Engine = func(c Config) (*Engine, error) {
		n.Add(1)
		return inner(c)
	}
	return &n
}

func TestManager_RecheckBeforeDownload(t *testing.T) {
	for _, tc := range []struct {
		name, reason string
		change       func(e *menv)
	}{
		{"project archived", "not_in_project", func(e *menv) { e.gate.set() }},
		{"project deselected", "not_enabled", func(e *menv) {
			c := onCfg()
			c.Projects = []string{"p2"}
			Save(ctx, e.db, *c)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newMEnv(t, onCfg())
			media := &countMedia{}
			e.deps.Media = media
			engines := e.countingEngine()
			m := NewManager(e.deps)
			e.accept(t, m, e.voice(t, "V1", "5")) // queued; workers not started yet
			e.next(t)
			tc.change(e)
			if tc.reason == "not_enabled" {
				m.Reconfigure(Load(ctx, e.db))
			}
			e.start(t, m)
			waitIdle(t, m)
			if media.n.Load() != 0 || engines.Load() != 0 {
				t.Fatalf("download %d engine %d", media.n.Load(), engines.Load())
			}
			if e.status(t, "V1") != "none" || len(e.hub.all()) != 1 {
				t.Fatalf("status %s pubs %d", e.status(t, "V1"), len(e.hub.all()))
			}
			a := e.audits(t)
			if len(a) != 1 || a[0].Result != "skipped" || !strings.Contains(a[0].Detail, "reason="+tc.reason) {
				t.Fatalf("audit %+v", a)
			}
		})
	}
}

func TestManager_RequeueRechecksMembership(t *testing.T) {
	e := newMEnv(t, onCfg())
	e.voice(t, "V1", "5")
	e.db.PutTranscriptPending(ctx, mchat, "V1", "audio", time.Now())
	e.gate.set() // the chat left every project while the sidecar was down
	media := &countMedia{}
	e.deps.Media = media
	engines := e.countingEngine()
	m := NewManager(e.deps)
	e.start(t, m)
	waitIdle(t, m)
	if media.n.Load() != 0 || engines.Load() != 0 || e.status(t, "V1") != "none" || len(e.hub.all()) != 0 {
		t.Fatalf("download %d engine %d status %s", media.n.Load(), engines.Load(), e.status(t, "V1"))
	}
}

func TestManager_ShutdownRemovesWrittenKeyframes(t *testing.T) {
	c := onCfg()
	c.Keyframes = true
	e := newMEnv(t, c)
	m := NewManager(e.deps)
	cx, cancel := context.WithCancel(ctx)
	kf := filepath.Join(e.media, sanitizeName(mchat), "VID.kf")
	wrote := false
	m.afterEngine = func() {
		_, err := os.Stat(kf)
		wrote = err == nil
		cancel() // shutdown arrives just as the engine finished
	}
	m.Start(cx)
	ev := model.Event{ID: "VID", Chat: mchat, Sender: mchat, TS: time.Now(), Type: "video", Media: &model.Media{Kind: "video", Raw: []byte("5")}}
	e.db.SaveMessage(ctx, ev)
	e.accept(t, m, ev)
	m.Wait()
	if !wrote {
		t.Fatal("engine wrote no keyframes; the test proves nothing")
	}
	if _, err := os.Stat(kf); !os.IsNotExist(err) {
		t.Fatal("keyframes left behind on shutdown")
	}
	if s := e.status(t, "VID"); s != "pending" {
		t.Fatalf("status %s", s)
	}
}

func TestManager_RemoveKeyframesOnlyInsideMedia(t *testing.T) {
	e := newMEnv(t, onCfg())
	m := NewManager(e.deps)
	outside := t.TempDir()
	os.WriteFile(filepath.Join(outside, "keep"), []byte("x"), 0o600)
	os.MkdirAll(e.media, 0o700)
	for _, d := range []string{outside, e.media, filepath.Join(e.media, "..")} {
		m.removeKeyframes(d)
	}
	if _, err := os.Stat(filepath.Join(outside, "keep")); err != nil {
		t.Fatal("removed a dir outside media")
	}
	if _, err := os.Stat(e.media); err != nil {
		t.Fatal("removed the media dir itself")
	}
}

func TestEngineFactory_CachesDiscoveryUntilRefresh(t *testing.T) {
	home := fakeHome(t)
	f := NewEngineFactory(Runner{Home: home}, filepath.Join(home, "models"))
	var probes atomic.Int32
	f.discover = func(w, ff string) Discovery {
		probes.Add(1)
		return Discovery{Whisper: Tool{Path: w, Found: true}, FFmpeg: Tool{Path: ff, Found: true}}
	}
	c := Default()
	c.WhisperPath, c.FFmpegPath = "/a/whisper-cli", "/a/ffmpeg"
	for i := 0; i < 3; i++ {
		f.Engine(c)
	}
	if n := probes.Load(); n != 1 {
		t.Fatalf("%d probes for 3 jobs", n)
	}
	c.FFmpegPath = "/b/ffmpeg" // other configured paths: probe again
	f.Engine(c)
	f.Engine(c)
	if n := probes.Load(); n != 2 {
		t.Fatalf("%d probes after a path change", n)
	}
	f.Refresh()
	f.Engine(c)
	if n := probes.Load(); n != 3 {
		t.Fatalf("%d probes after refresh", n)
	}
}

func TestManager_RefreshesToolsOnStartAndReconfigure(t *testing.T) {
	e := newMEnv(t, onCfg())
	var refreshes atomic.Int32
	e.deps.RefreshTools = func() { refreshes.Add(1) }
	m := NewManager(e.deps)
	e.start(t, m)
	m.Reconfigure(*onCfg())
	m.RefreshTools()
	if n := refreshes.Load(); n != 3 {
		t.Fatalf("%d refreshes", n)
	}
}
