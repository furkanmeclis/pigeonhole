package control

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"github.com/furkanmeclis/pigeonhole/sidecar/internal/ext/transcribe"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/gate"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/limits"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/monitor"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/store"
)

type fakeMgr struct {
	mu        sync.Mutex
	cfgs      []transcribe.Config
	refreshes int
}

func (f *fakeMgr) RefreshTools() { f.mu.Lock(); f.refreshes++; f.mu.Unlock() }

func (f *fakeMgr) Reconfigure(c transcribe.Config) {
	f.mu.Lock()
	f.cfgs = append(f.cfgs, c)
	f.mu.Unlock()
}
func (f *fakeMgr) Jobs() (int, int) { return 0, 0 }

// skipWithoutShellDoubles skips a test that runs the transcribe test doubles, which are shell
// scripts and do not run on Windows.
func skipWithoutShellDoubles(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the test doubles are shell scripts")
	}
}

func fakeTool(t *testing.T, name string) string {
	t.Helper()
	p, err := filepath.Abs(filepath.Join("..", "ext", "transcribe", "testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// fakeDiscover finds a tool only at its configured path.
func fakeDiscover(_ context.Context, whisper, ffmpeg string) transcribe.Discovery {
	d := transcribe.Discovery{Whisper: transcribe.Tool{Name: "whisper-cli"}, FFmpeg: transcribe.Tool{Name: "ffmpeg"}}
	if whisper != "" && transcribe.ValidateBinary(whisper) == nil {
		d.Whisper = transcribe.Tool{Name: "whisper-cli", Path: whisper, Found: true}
	}
	if ffmpeg != "" && transcribe.ValidateBinary(ffmpeg) == nil {
		d.FFmpeg = transcribe.Tool{Name: "ffmpeg", Path: ffmpeg, Version: "7.1-fake", Found: true}
	}
	var missing []string
	if !d.Whisper.Found {
		missing = append(missing, "whisper-cpp")
	}
	if !d.FFmpeg.Found {
		missing = append(missing, "ffmpeg")
	}
	if len(missing) > 0 {
		d.InstallCommand = "brew install " + strings.Join(missing, " ")
	}
	return d
}

type extEnv struct {
	*apiEnv
	home   string
	models string
	mgr    *fakeMgr
	td     *TranscribeDeps
	body   []byte
	model  transcribe.ModelInfo
	hits   chan struct{}
	block  chan struct{}
}

func newExtEnv(t *testing.T) *extEnv {
	t.Helper()
	ctx := context.Background()
	home := t.TempDir()
	db, err := store.Open(ctx, filepath.Join(home, "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	e := &extEnv{apiEnv: &apiEnv{t: t, db: db, wa: newFakeWA(), hub: monitor.New(nil), lim: limits.New(limits.DefaultConfig(), nil)},
		home: home, models: filepath.Join(home, "models"), mgr: &fakeMgr{}, hits: make(chan struct{}, 10), block: make(chan struct{})}
	os.MkdirAll(filepath.Join(home, "tmp"), 0o700)
	e.g = gate.New(db.MembershipIndex, gate.StoreResolver(db.PNForLID))
	e.g.Reload(ctx)
	e.body = bytes.Repeat([]byte("model!"), 400000)
	sum := sha256.Sum256(e.body)
	e.model = transcribe.ModelInfo{ID: "base", File: "ggml-base.bin", Size: int64(len(e.body)), SHA256: hex.EncodeToString(sum[:]), Speed: "fast", Quality: "good"}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		e.hits <- struct{}{}
		w.Header().Set("Content-Length", strconv.Itoa(len(e.body)))
		w.Write(e.body[:len(e.body)/2])
		w.(http.Flusher).Flush()
		select {
		case <-e.block:
		case <-r.Context().Done():
			return
		}
		w.Write(e.body[len(e.body)/2:])
	}))
	t.Cleanup(srv.Close)
	t.Cleanup(func() {
		select {
		case <-e.block:
		default:
			close(e.block)
		}
	})
	r := transcribe.Runner{Home: home}
	e.td = &TranscribeDeps{Manager: e.mgr, Runner: r, ModelsDir: e.models,
		Downloader: &transcribe.Downloader{Client: srv.Client(), Dir: e.models, BaseURL: srv.URL},
		Catalog:    []transcribe.ModelInfo{e.model},
		Discover:   fakeDiscover, Say: fakeTool(t, "fake-say"), RAM: func() uint64 { return 4 << 30 }}
	e.api = New(Deps{Store: db, WA: e.wa, Gate: e.g, Hub: e.hub, Limiter: e.lim, Token: testToken, Version: "test",
		Log: zerolog.Nop(), Heartbeat: 50 * time.Millisecond, MonitorPoll: 20 * time.Millisecond, Transcribe: e.td})
	t.Cleanup(e.api.Close)
	e.srv = httptest.NewServer(e.api)
	t.Cleanup(e.srv.Close)
	return e
}

func (e *extEnv) installModel() {
	e.t.Helper()
	os.MkdirAll(e.models, 0o700)
	os.WriteFile(filepath.Join(e.models, e.model.File), e.body, 0o600)
	os.WriteFile(filepath.Join(e.models, e.model.File+".ok"), []byte(e.model.SHA256+"\n"), 0o600)
}

func (e *extEnv) events(ctx context.Context) chan string {
	e.t.Helper()
	r, _ := http.NewRequestWithContext(ctx, "GET", e.srv.URL+"/api/events", nil)
	r.Header.Set("X-Control-Token", testToken)
	resp, err := http.DefaultClient.Do(r)
	if err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(func() { resp.Body.Close() })
	lines := make(chan string, 1000)
	go func() {
		sc := bufio.NewScanner(resp.Body)
		sc.Buffer(make([]byte, 1<<20), 1<<20)
		for sc.Scan() {
			lines <- sc.Text()
		}
		close(lines)
	}()
	waitFor(e.t, lines, "event: state")
	return lines
}

func TestExt_ListDefaultsOff(t *testing.T) {
	e := newExtEnv(t)
	code, b := e.req("GET", "/api/extensions", nil, nil)
	if code != 200 || strings.TrimSpace(string(b)) != `[{"id":"transcribe","enabled":false,"version":"1"}]` {
		t.Fatalf("%d %s", code, b)
	}
	var st struct {
		Config    transcribe.Config    `json:"config"`
		Discovery transcribe.Discovery `json:"discovery"`
		Models    []struct {
			ID                   string
			Size                 int64
			Present, Recommended bool
		} `json:"models"`
		RAM      uint64          `json:"ram_bytes"`
		Jobs     map[string]int  `json:"jobs"`
		Download json.RawMessage `json:"download"`
	}
	e.ok("GET", "/api/extensions/transcribe", nil, &st)
	if st.Config.Enabled || st.Discovery.InstallCommand != "brew install whisper-cpp ffmpeg" || len(st.Models) != 1 ||
		st.Models[0].Present || !st.Models[0].Recommended || st.RAM != 4<<30 || string(st.Download) != "null" {
		t.Fatalf("%+v %s", st, st.Download)
	}
	// "Check again" (a fresh GET) makes the jobs look for the tools again
	e.mgr.mu.Lock()
	n := e.mgr.refreshes
	e.mgr.mu.Unlock()
	if n != 1 {
		t.Fatalf("refreshes %d", n)
	}
	// without the extension wired, the routes do not exist
	plain := newAPIEnv(t)
	if code, _ := plain.req("GET", "/api/extensions/transcribe", nil, nil); code != 404 {
		t.Fatalf("unwired: %d", code)
	}
}

func TestExt_PutValidation400(t *testing.T) {
	e := newExtEnv(t)
	code, b := e.req("PUT", "/api/extensions/transcribe", map[string]any{"max_seconds": 5}, nil)
	if code != 400 || !strings.Contains(string(b), "max_seconds: must be 10..3600") {
		t.Fatalf("%d %s", code, b)
	}
	if _, ok, _ := e.db.GetSetting(context.Background(), transcribe.SettingKey); ok {
		t.Fatal("saved")
	}
	if code, _ := e.req("PUT", "/api/extensions/transcribe", map[string]any{"bogus": 1}, nil); code != 400 {
		t.Fatalf("unknown field: %d", code)
	}
}

func TestExt_EnableWithoutSetup409(t *testing.T) {
	skipWithoutShellDoubles(t)
	e := newExtEnv(t)
	code, b := e.req("PUT", "/api/extensions/transcribe", map[string]any{"enabled": true}, nil)
	var out struct {
		Error   string   `json:"error"`
		Missing []string `json:"missing"`
	}
	json.Unmarshal(b, &out)
	if code != 409 || out.Error != "setup_incomplete" || strings.Join(out.Missing, ",") != "whisper,ffmpeg,model" {
		t.Fatalf("%d %s", code, b)
	}
	code, b = e.req("PUT", "/api/extensions/transcribe", map[string]any{"enabled": true, "ffmpeg_path": fakeTool(t, "fake-ffmpeg")}, nil)
	json.Unmarshal(b, &out)
	if code != 409 || strings.Join(out.Missing, ",") != "whisper,model" {
		t.Fatalf("%d %s", code, b)
	}
	if len(e.mgr.cfgs) != 0 {
		t.Fatal("reconfigured")
	}
}

func TestExt_EnableWithFakesOK(t *testing.T) {
	skipWithoutShellDoubles(t)
	e := newExtEnv(t)
	e.installModel()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	lines := e.events(ctx)
	body := map[string]any{"enabled": true, "model": "base", "whisper_path": fakeTool(t, "fake-whisper-cli"), "ffmpeg_path": fakeTool(t, "fake-ffmpeg"), "language": "tr"}
	var st struct {
		Config transcribe.Config `json:"config"`
	}
	e.ok("PUT", "/api/extensions/transcribe", body, &st)
	if !st.Config.Enabled || st.Config.Language != "tr" || st.Config.Model != "base" {
		t.Fatalf("%+v", st.Config)
	}
	if c := transcribe.Load(context.Background(), e.db); !c.Enabled || c.Language != "tr" {
		t.Fatalf("stored %+v", c)
	}
	if len(e.mgr.cfgs) != 1 || !e.mgr.cfgs[0].Enabled {
		t.Fatalf("reconfigure %+v", e.mgr.cfgs)
	}
	a := e.lastAudit("extension.update")
	if a.Result != "ok" || !strings.Contains(a.Detail, "enabled=true") || !strings.Contains(a.Detail, "language=tr") || strings.Contains(a.Detail, "max_seconds") {
		t.Fatalf("audit %+v", a)
	}
	waitFor(t, lines, "event: extensions")
	// a partial PUT keeps the rest
	e.ok("PUT", "/api/extensions/transcribe", map[string]any{"concurrency": 2}, &st)
	if !st.Config.Enabled || st.Config.Language != "tr" || st.Config.Concurrency != 2 {
		t.Fatalf("%+v", st.Config)
	}
	code, _ := e.req("GET", "/api/extensions", nil, nil)
	if code != 200 {
		t.Fatal(code)
	}
}

func TestExt_PutRejectsNonExecPath(t *testing.T) {
	e := newExtEnv(t)
	plain := filepath.Join(t.TempDir(), "ffmpeg")
	os.WriteFile(plain, []byte("x"), 0o644)
	for _, p := range []string{plain, t.TempDir(), "/nonexistent/ffmpeg"} {
		code, b := e.req("PUT", "/api/extensions/transcribe", map[string]any{"ffmpeg_path": p}, nil)
		if code != 400 || !strings.Contains(string(b), "ffmpeg_path:") {
			t.Fatalf("%s: %d %s", p, code, b)
		}
	}
	mp := filepath.Join(t.TempDir(), "m.bin")
	os.WriteFile(mp, []byte("not a model"), 0o600)
	code, b := e.req("PUT", "/api/extensions/transcribe", map[string]any{"model": "custom", "model_path": mp}, nil)
	if code != 400 || !strings.Contains(string(b), "model_path:") {
		t.Fatalf("custom: %d %s", code, b)
	}
}

func TestExt_DownloadProgressAndSingleFlight(t *testing.T) {
	e := newExtEnv(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	lines := e.events(ctx)
	if code, b := e.req("POST", "/api/extensions/transcribe/models/base/download", nil, nil); code != 202 {
		t.Fatalf("%d %s", code, b)
	}
	<-e.hits
	if code, b := e.req("POST", "/api/extensions/transcribe/models/base/download", nil, nil); code != 409 || !strings.Contains(string(b), "download_running") {
		t.Fatalf("second: %d %s", code, b)
	}
	if code, _ := e.req("POST", "/api/extensions/transcribe/models/huge/download", nil, nil); code != 404 {
		t.Fatalf("unknown model: %d", code)
	}
	close(e.block)
	for {
		waitFor(t, lines, "event: model_download")
		d := waitFor(t, lines, "data: ")
		if strings.Contains(d, `"status":"done"`) {
			break
		}
		if strings.Contains(d, `"status":"failed"`) {
			t.Fatal(d)
		}
	}
	if !transcribe.Present(e.models, e.model) {
		t.Fatal("model not installed")
	}
	if a := e.lastAudit("extension.model_download"); a.Result != "ok" || !strings.Contains(a.Detail, "model=base") {
		t.Fatalf("audit %+v", a)
	}
}

func TestExt_DownloadCancel(t *testing.T) {
	e := newExtEnv(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	lines := e.events(ctx)
	e.ok("POST", "/api/extensions/transcribe/models/base/download", nil, nil)
	<-e.hits
	if code, _ := e.req("DELETE", "/api/extensions/transcribe/models/base/download", nil, nil); code != 200 {
		t.Fatalf("cancel: %d", code)
	}
	for {
		waitFor(t, lines, "event: model_download")
		if d := waitFor(t, lines, "data: "); strings.Contains(d, `"status":"cancelled"`) {
			break
		}
	}
	if transcribe.Present(e.models, e.model) {
		t.Fatal("installed after cancel")
	}
	if code, _ := e.req("DELETE", "/api/extensions/transcribe/models/base/download", nil, nil); code != 404 {
		t.Fatalf("nothing to cancel: %d", code)
	}
}

func TestExt_TestSampleWithFakes(t *testing.T) {
	skipWithoutShellDoubles(t)
	e := newExtEnv(t)
	e.installModel()
	e.ok("PUT", "/api/extensions/transcribe", map[string]any{"model": "base", "whisper_path": fakeTool(t, "fake-whisper-cli"), "ffmpeg_path": fakeTool(t, "fake-ffmpeg")}, nil)
	var out struct {
		OK        bool     `json:"ok"`
		Text      string   `json:"text"`
		Languages []string `json:"languages"`
		Error     string   `json:"error"`
	}
	e.ok("POST", "/api/extensions/transcribe/test", nil, &out)
	if !out.OK || out.Text != "Merhaba dünya" || len(out.Languages) != 1 {
		t.Fatalf("%+v", out)
	}
	if a := e.lastAudit("extension.test"); a.Result != "ok" || strings.Contains(a.Detail, "Merhaba") {
		t.Fatalf("audit %+v", a)
	}
	es, _ := os.ReadDir(filepath.Join(e.home, "tmp"))
	if len(es) != 0 {
		t.Fatalf("temp left: %v", es)
	}
	// tools missing: ok=false with a code
	e.td.Say = "/nonexistent/say"
	e.ok("POST", "/api/extensions/transcribe/test", nil, &out)
	if out.OK || out.Error == "" {
		t.Fatalf("%+v", out)
	}
}

func TestExt_RequiresControlToken(t *testing.T) {
	e := newExtEnv(t)
	for _, p := range []string{"/api/extensions", "/api/extensions/transcribe"} {
		if code, _ := e.req("GET", p, nil, map[string]string{"X-Control-Token": ""}); code != 401 {
			t.Fatalf("%s: %d", p, code)
		}
	}
	if code, _ := e.req("PUT", "/api/extensions/transcribe", map[string]any{"enabled": false}, map[string]string{"X-Control-Token": "x"}); code != 401 {
		t.Fatal(code)
	}
}

func TestExt_JobsSSECoalesced(t *testing.T) {
	e := newExtEnv(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	lines := e.events(ctx)
	for i := 0; i < 50; i++ {
		e.api.PublishJobs(1, i)
	}
	e.api.PublishJobs(0, 0)
	n := 0
	deadline := time.After(1500 * time.Millisecond)
	last := ""
loop:
	for {
		select {
		case l := <-lines:
			if l == "event: jobs" {
				n++
				last = waitFor(t, lines, "data: ")
			}
		case <-deadline:
			break loop
		}
	}
	if n == 0 || n > 8 || !strings.Contains(last, `"running":0`) || !strings.Contains(last, `"queued":0`) {
		t.Fatalf("n=%d last=%q", n, last)
	}
}
