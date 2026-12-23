package control

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/furkanmeclis/pigeonhole/sidecar/internal/ext"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/ext/transcribe"
)

// TranscribeDeps wire the transcription extension into the control API.
type TranscribeDeps struct {
	// Manager is the running job manager (*transcribe.Manager).
	Manager interface {
		Reconfigure(transcribe.Config)
		Jobs() (running, queued int)
		// RefreshTools makes the next job look for the tools again.
		RefreshTools()
	}
	Runner     transcribe.Runner // Home = Pigeonhole home
	ModelsDir  string
	Downloader *transcribe.Downloader
	// Catalog lists the downloadable models (nil = transcribe.Catalog).
	Catalog []transcribe.ModelInfo
	// Discover finds the tools (nil = transcribe.Discover with Runner).
	Discover func(ctx context.Context, whisperPath, ffmpegPath string) transcribe.Discovery
	// Say is the macOS speech tool used to make the self-test sample ("" = /usr/bin/say).
	Say string
	// RAM reports the Mac's memory (nil = transcribe.RAMBytes).
	RAM func() uint64
}

const (
	sseThrottle = 250 * time.Millisecond
	testTimeout = 3 * time.Minute
	testPhrase  = "Pigeonhole transcription test"
)

// extState is the API's extension state: the running model download and job coalescing.
type extState struct {
	mu sync.Mutex // serializes config changes
	dl struct {
		sync.Mutex
		cur    *downloadState
		cancel context.CancelFunc
		last   time.Time
	}
	jobs struct {
		sync.Mutex
		last    time.Time
		pending *[2]int
		timer   *time.Timer
	}
}

type downloadState struct {
	ID     string `json:"id"`
	Done   int64  `json:"done"`
	Total  int64  `json:"total"`
	Status string `json:"status"` // running | done | failed | cancelled
	Error  string `json:"error,omitempty"`
}

func (a *API) extensionRoutes(m *http.ServeMux) {
	m.HandleFunc("GET /api/extensions", a.listExtensions)
	m.HandleFunc("GET /api/privacy/masking", a.getMasking)
	m.HandleFunc("PUT /api/privacy/masking", a.putMasking)
	m.HandleFunc("GET /api/alerts/keywords", a.getKeywords)
	m.HandleFunc("PUT /api/alerts/keywords", a.putKeywords)
	m.HandleFunc("GET /api/extensions/transcribe", a.tx(a.getTranscribe))
	m.HandleFunc("PUT /api/extensions/transcribe", a.tx(a.putTranscribe))
	m.HandleFunc("POST /api/extensions/transcribe/models/{id}/download", a.tx(a.startDownload))
	m.HandleFunc("DELETE /api/extensions/transcribe/models/{id}/download", a.tx(a.cancelDownload))
	m.HandleFunc("POST /api/extensions/transcribe/test", a.tx(a.testTranscribe))
}

// tx answers 404 when the extension is not wired.
func (a *API) tx(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if a.d.Transcribe == nil {
			writeErr(w, http.StatusNotFound, "not found")
			return
		}
		h(w, r)
	}
}

func (a *API) catalog() []transcribe.ModelInfo {
	if a.d.Transcribe.Catalog != nil {
		return a.d.Transcribe.Catalog
	}
	return transcribe.Catalog
}

func (a *API) modelInfo(id string) (transcribe.ModelInfo, bool) {
	for _, m := range a.catalog() {
		if m.ID == id {
			return m, true
		}
	}
	return transcribe.ModelInfo{}, false
}

func (a *API) discover(ctx context.Context, c transcribe.Config) transcribe.Discovery {
	td := a.d.Transcribe
	if td.Discover != nil {
		return td.Discover(ctx, c.WhisperPath, c.FFmpegPath)
	}
	return transcribe.Discover(ctx, td.Runner, c.WhisperPath, c.FFmpegPath)
}

func (a *API) ram() uint64 {
	if a.d.Transcribe.RAM != nil {
		return a.d.Transcribe.RAM()
	}
	return transcribe.RAMBytes()
}

// modelFile returns the configured model file if it is in place (verified download or a
// valid custom model).
func (a *API) modelFile(c transcribe.Config) (string, bool) {
	if c.Model == "custom" {
		return c.ModelPath, transcribe.CheckCustomModel(c.ModelPath) == nil
	}
	m, ok := a.modelInfo(c.Model)
	if !ok || !transcribe.Present(a.d.Transcribe.ModelsDir, m) {
		return "", false
	}
	return transcribe.ModelPath(a.d.Transcribe.ModelsDir, m), true
}

func (a *API) modelReady(c transcribe.Config) bool {
	_, ok := a.modelFile(c)
	return ok
}

func (a *API) listExtensions(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, ext.List(r.Context(), a.d.Store))
}

type modelRow struct {
	ID          string `json:"id"`
	Size        int64  `json:"size"`
	Speed       string `json:"speed"`
	Quality     string `json:"quality"`
	Present     bool   `json:"present"`
	Recommended bool   `json:"recommended"`
}

func (a *API) transcribeState(ctx context.Context) map[string]any {
	td := a.d.Transcribe
	c := transcribe.Load(ctx, a.d.Store)
	ram := a.ram()
	rec := transcribe.Recommend(ram)
	rows := []modelRow{}
	for _, m := range a.catalog() {
		rows = append(rows, modelRow{ID: m.ID, Size: m.Size, Speed: m.Speed, Quality: m.Quality,
			Present: transcribe.Present(td.ModelsDir, m), Recommended: m.ID == rec})
	}
	running, queued := 0, 0
	if td.Manager != nil {
		running, queued = td.Manager.Jobs()
	}
	var dl *downloadState
	a.ext.dl.Lock()
	if a.ext.dl.cur != nil {
		cp := *a.ext.dl.cur
		dl = &cp
	}
	a.ext.dl.Unlock()
	return map[string]any{
		"config": c, "discovery": a.discover(ctx, c), "models": rows, "ram_bytes": ram,
		"jobs": map[string]int{"running": running, "queued": queued}, "download": dl,
	}
}

func (a *API) getTranscribe(w http.ResponseWriter, r *http.Request) {
	// The page fetches this on open and on "Check again": the jobs then use what it found.
	if m := a.d.Transcribe.Manager; m != nil {
		m.RefreshTools()
	}
	writeJSON(w, http.StatusOK, a.transcribeState(r.Context()))
}

// configChanges lists "key=value" for every key that differs between old and new.
func configChanges(old, cur any) []string {
	var o, n map[string]any
	ob, _ := json.Marshal(old)
	nb, _ := json.Marshal(cur)
	_ = json.Unmarshal(ob, &o)
	_ = json.Unmarshal(nb, &n)
	var out []string
	for k, v := range n {
		if fmt.Sprint(o[k]) != fmt.Sprint(v) {
			vs := fmt.Sprint(v)
			if l, ok := v.([]any); ok {
				parts := make([]string, len(l))
				for i, x := range l {
					parts[i] = fmt.Sprint(x)
				}
				vs = strings.Join(parts, ",")
			}
			out = append(out, k+"="+vs)
		}
	}
	sort.Strings(out)
	return out
}

func (a *API) putTranscribe(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	a.ext.mu.Lock()
	defer a.ext.mu.Unlock()
	old := transcribe.Load(ctx, a.d.Store)
	c := old
	if !decode(w, r, &c) { // partial: absent fields keep their current values
		return
	}
	if err := c.Validate(); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	d := a.discover(ctx, c)
	for _, p := range []struct {
		field, path string
		tool        transcribe.Tool
	}{{"whisper_path", c.WhisperPath, d.Whisper}, {"ffmpeg_path", c.FFmpegPath, d.FFmpeg}} {
		if p.path == "" {
			continue
		}
		if err := transcribe.ValidateBinary(p.path); err != nil {
			writeErr(w, http.StatusBadRequest, p.field+": "+err.Error())
			return
		}
		if !p.tool.Found || p.tool.Path != p.path {
			writeErr(w, http.StatusBadRequest, p.field+": not a working "+p.tool.Name)
			return
		}
	}
	if c.Model == "custom" {
		if err := transcribe.CheckCustomModel(c.ModelPath); err != nil {
			writeErr(w, http.StatusBadRequest, "model_path: "+err.Error())
			return
		}
	}
	if c.Enabled {
		var missing []string
		if !d.Whisper.Found {
			missing = append(missing, "whisper")
		}
		if !d.FFmpeg.Found {
			missing = append(missing, "ffmpeg")
		}
		if !a.modelReady(c) {
			missing = append(missing, "model")
		}
		if len(missing) > 0 {
			writeJSON(w, http.StatusConflict, map[string]any{"error": "setup_incomplete", "missing": missing})
			return
		}
	}
	if err := transcribe.Save(ctx, a.d.Store, c); err != nil {
		a.internal(w, err, "save extension config")
		return
	}
	if m := a.d.Transcribe.Manager; m != nil {
		m.Reconfigure(c)
	}
	a.audit(ctx, "extension.update", "transcribe", "ok", strings.Join(configChanges(old, c), "; "))
	st := a.transcribeState(ctx)
	a.bus.pub(sseMsg{"extensions", st})
	writeJSON(w, http.StatusOK, st)
}

func (a *API) publishDownload(force bool) {
	a.ext.dl.Lock()
	if a.ext.dl.cur == nil {
		a.ext.dl.Unlock()
		return
	}
	now := time.Now()
	if !force && now.Sub(a.ext.dl.last) < sseThrottle {
		a.ext.dl.Unlock()
		return
	}
	a.ext.dl.last = now
	cp := *a.ext.dl.cur
	a.ext.dl.Unlock()
	a.bus.pub(sseMsg{"model_download", cp})
}

func (a *API) startDownload(w http.ResponseWriter, r *http.Request) {
	m, ok := a.modelInfo(r.PathValue("id"))
	if !ok {
		writeErr(w, http.StatusNotFound, "unknown model")
		return
	}
	td := a.d.Transcribe
	if td.Downloader == nil {
		writeErr(w, http.StatusNotFound, "download unavailable")
		return
	}
	a.ext.dl.Lock()
	if a.ext.dl.cur != nil && a.ext.dl.cur.Status == "running" {
		a.ext.dl.Unlock()
		writeErr(w, http.StatusConflict, "download_running")
		return
	}
	ctx, cancel := context.WithCancel(a.d.Ctx)
	a.ext.dl.cur = &downloadState{ID: m.ID, Total: m.Size, Status: "running"}
	a.ext.dl.cancel = cancel
	a.ext.dl.Unlock()
	a.publishDownload(true)
	go func() {
		defer cancel()
		_, err := td.Downloader.Download(ctx, m, func(done, total int64) {
			a.ext.dl.Lock()
			a.ext.dl.cur.Done, a.ext.dl.cur.Total = done, total
			a.ext.dl.Unlock()
			a.publishDownload(false)
		})
		result, detail := "ok", "model="+m.ID
		a.ext.dl.Lock()
		switch {
		case err == nil:
			a.ext.dl.cur.Status, a.ext.dl.cur.Done = "done", m.Size
		case errors.Is(err, context.Canceled):
			a.ext.dl.cur.Status = "cancelled"
			result, detail = "error", detail+"; reason=cancelled"
		default:
			a.ext.dl.cur.Status, a.ext.dl.cur.Error = "failed", err.Error()
			result, detail = "error", detail+"; reason="+err.Error()
		}
		a.ext.dl.cancel = nil
		a.ext.dl.Unlock()
		a.audit(context.Background(), "extension.model_download", "transcribe", result, detail)
		a.publishDownload(true)
	}()
	writeJSON(w, http.StatusAccepted, map[string]string{"id": m.ID, "status": "running"})
}

func (a *API) cancelDownload(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	a.ext.dl.Lock()
	defer a.ext.dl.Unlock()
	if a.ext.dl.cur == nil || a.ext.dl.cur.ID != id || a.ext.dl.cur.Status != "running" || a.ext.dl.cancel == nil {
		writeErr(w, http.StatusNotFound, "no download running")
		return
	}
	a.ext.dl.cancel()
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// testTranscribe makes a spoken sample with say and transcribes it with the current setup.
func (a *API) testTranscribe(w http.ResponseWriter, r *http.Request) {
	td := a.d.Transcribe
	ctx, cancel := context.WithTimeout(r.Context(), testTimeout)
	defer cancel()
	start := time.Now()
	fail := func(code string) {
		a.audit(r.Context(), "extension.test", "transcribe", "error", "reason="+code)
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": code})
	}
	c := transcribe.Load(ctx, a.d.Store)
	d := a.discover(ctx, c)
	if !d.Whisper.Found || !d.FFmpeg.Found {
		fail(transcribe.CodeToolMissing)
		return
	}
	model, ok := a.modelFile(c)
	if !ok {
		fail(transcribe.CodeModelMissing)
		return
	}
	eng := &transcribe.Engine{Runner: td.Runner, Whisper: d.Whisper.Path, FFmpeg: d.FFmpeg.Path, Model: model, ModelID: c.Model}
	tmpRoot := filepath.Join(td.Runner.Home, "tmp")
	if err := os.MkdirAll(tmpRoot, 0o700); err != nil {
		fail(transcribe.CodeInterrupted)
		return
	}
	tmp, err := os.MkdirTemp(tmpRoot, "tx-test-*")
	if err != nil {
		fail(transcribe.CodeInterrupted)
		return
	}
	defer os.RemoveAll(tmp)
	say := td.Say
	if say == "" {
		say = "/usr/bin/say"
	}
	sample := filepath.Join(tmp, "sample.aiff")
	if _, _, err := td.Runner.Run(ctx, say, []string{"-o", sample, testPhrase}, time.Minute); err != nil {
		fail(transcribe.CodeToolMissing)
		return
	}
	t, err := eng.Transcribe(ctx, transcribe.Job{Input: sample, Kind: "audio", Language: "auto", MaxSeconds: 600})
	if err != nil {
		fail(jobCode(err))
		return
	}
	ms := time.Since(start).Milliseconds()
	a.audit(r.Context(), "extension.test", "transcribe", "ok", fmt.Sprintf("model=%s; ms=%d", c.Model, ms))
	langs := t.Languages
	if langs == nil {
		langs = []string{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "text": t.Text, "languages": langs, "ms": ms})
}

func jobCode(err error) string {
	var je *transcribe.JobError
	if errors.As(err, &je) {
		return je.Code
	}
	return transcribe.CodeToolMissing
}

// PublishJobs sends the SSE event jobs {running, queued}, coalesced to at most 4 per second
// (the latest counts always arrive). Safe to call from any goroutine (Manager.OnJobs).
func (a *API) PublishJobs(running, queued int) {
	j := &a.ext.jobs
	j.Lock()
	defer j.Unlock()
	v := [2]int{running, queued}
	j.pending = &v
	if j.timer != nil {
		return // a flush is scheduled and will send the latest value
	}
	wait := sseThrottle - time.Since(j.last)
	if wait <= 0 {
		a.flushJobsLocked()
		return
	}
	j.timer = time.AfterFunc(wait, func() {
		j.Lock()
		defer j.Unlock()
		j.timer = nil
		a.flushJobsLocked()
	})
}

func (a *API) flushJobsLocked() {
	j := &a.ext.jobs
	if j.pending == nil {
		return
	}
	v := *j.pending
	j.pending = nil
	j.last = time.Now()
	a.bus.pub(sseMsg{"jobs", map[string]int{"running": v[0], "queued": v[1]}})
}
