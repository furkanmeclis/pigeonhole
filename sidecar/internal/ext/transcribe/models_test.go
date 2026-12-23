package transcribe

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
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
)

func TestCatalog_PinnedValues(t *testing.T) {
	if len(Catalog) != 5 {
		t.Fatalf("%d entries", len(Catalog))
	}
	base, ok := ModelByID("base")
	if !ok || base.SHA256 != "60ed5bc3dd14eea856493d334349b405782ddcaf0028d4b5df4088345fba2efe" || base.Size != 147951465 {
		t.Fatalf("base %+v", base)
	}
	if u := ModelURL(base); u != "https://huggingface.co/ggerganov/whisper.cpp/resolve/5359861c739e955e79d9a303bcbc70fb988958b1/ggml-base.bin" {
		t.Fatal(u)
	}
	ids := map[string]bool{}
	for _, m := range Catalog {
		if len(m.SHA256) != 64 || m.Size <= 0 || m.Speed == "" || m.Quality == "" || ids[m.ID] {
			t.Fatalf("bad entry %+v", m)
		}
		ids[m.ID] = true
	}
	for _, id := range []string{"tiny", "base", "small", "medium", "large-v3-turbo"} {
		if !ids[id] {
			t.Fatalf("missing %s", id)
		}
	}
}

func TestRecommend(t *testing.T) {
	for ram, want := range map[uint64]string{4 * gib: "base", 8 * gib: "small", 16 * gib: "large-v3-turbo", 0: "base", 64 * gib: "large-v3-turbo"} {
		if got := Recommend(ram); got != want {
			t.Errorf("%d: %s want %s", ram, got, want)
		}
	}
}

func testModel(body []byte) ModelInfo {
	s := sha256.Sum256(body)
	return ModelInfo{ID: "test", File: "ggml-test.bin", Size: int64(len(body)), SHA256: hex.EncodeToString(s[:])}
}

func serve(t *testing.T, h http.HandlerFunc) (*httptest.Server, *Downloader) {
	t.Helper()
	srv := httptest.NewTLSServer(h)
	t.Cleanup(srv.Close)
	return srv, &Downloader{Client: srv.Client(), Dir: filepath.Join(t.TempDir(), "models"), BaseURL: srv.URL + "/m"}
}

func assertNothing(t *testing.T, d *Downloader, m ModelInfo) {
	t.Helper()
	if _, err := os.Stat(ModelPath(d.Dir, m)); !os.IsNotExist(err) {
		t.Fatalf("model file present: %v", err)
	}
	es, _ := os.ReadDir(d.Dir)
	for _, e := range es {
		t.Fatalf("left behind: %s", e.Name())
	}
	if Present(d.Dir, m) {
		t.Fatal("must not be present")
	}
}

func TestDownload_OKAtomicRename0600(t *testing.T) {
	body := bytes.Repeat([]byte("whisper!"), 400000) // 3.2 MB
	m := testModel(body)
	_, d := serve(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/m/ggml-test.bin" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(body)))
		w.Write(body)
	})
	var last [2]int64
	calls := 0
	p, err := d.Download(ctx, m, func(done, total int64) { last = [2]int64{done, total}; calls++ })
	if err != nil {
		t.Fatal(err)
	}
	if p != ModelPath(d.Dir, m) || last != [2]int64{m.Size, m.Size} || calls < 2 {
		t.Fatalf("p=%s last=%v calls=%d", p, last, calls)
	}
	fi, _ := os.Stat(p)
	di, _ := os.Stat(d.Dir)
	if (runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600) || (runtime.GOOS != "windows" && di.Mode().Perm() != 0o700) {
		t.Fatalf("modes %v %v", fi.Mode(), di.Mode())
	}
	if !Present(d.Dir, m) {
		t.Fatal("must be present")
	}
	es, _ := os.ReadDir(d.Dir)
	if len(es) != 2 { // model + .ok marker
		t.Fatalf("entries %v", es)
	}
	// a file of the right size but without the marker is not trusted
	os.Remove(p + ".ok")
	if Present(d.Dir, m) {
		t.Fatal("present without marker")
	}
}

func TestDownload_HashMismatchLeavesNothing(t *testing.T) {
	body := []byte("served bytes")
	m := testModel([]byte("other bytes!"))
	_, d := serve(t, func(w http.ResponseWriter, r *http.Request) { w.Write(body) })
	_, err := d.Download(ctx, m, nil)
	if err == nil || !strings.Contains(err.Error(), "checksum") {
		t.Fatalf("err %v", err)
	}
	assertNothing(t, d, m)
}

func TestDownload_SizeMismatchAborts(t *testing.T) {
	body := bytes.Repeat([]byte("x"), 1000)
	m := testModel(body[:100])
	// no Content-Length (streamed): the LimitReader stops after Size+1 bytes
	_, d := serve(t, func(w http.ResponseWriter, r *http.Request) {
		w.(http.Flusher).Flush()
		w.Write(body)
	})
	if _, err := d.Download(ctx, m, nil); err == nil || !strings.Contains(err.Error(), "size") {
		t.Fatalf("err %v", err)
	}
	assertNothing(t, d, m)
	// announced length differs: rejected before writing anything
	_, d = serve(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "1000")
		w.Write(body)
	})
	if _, err := d.Download(ctx, m, nil); err == nil || !strings.Contains(err.Error(), "size") {
		t.Fatalf("err %v", err)
	}
	assertNothing(t, d, m)
}

func TestDownload_CancelRemovesPart(t *testing.T) {
	body := bytes.Repeat([]byte("y"), 3<<20)
	m := testModel(body)
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	_, d := serve(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", strconv.Itoa(len(body)))
		w.Write(body[:3<<19])
		w.(http.Flusher).Flush()
		select {
		case <-r.Context().Done():
		case <-release:
		}
	})
	c, cancel := context.WithCancel(ctx)
	defer cancel()
	var once sync.Once
	_, err := d.Download(c, m, func(done, total int64) {
		if done < total {
			once.Do(cancel)
		}
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err %v", err)
	}
	assertNothing(t, d, m)
}

func TestDownload_RejectsForeignRedirect(t *testing.T) {
	m := testModel([]byte("payload"))
	for _, target := range []string{"http://127.0.0.1/x", "https://evil.example/x"} {
		_, d := serve(t, func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, target, http.StatusFound)
		})
		_, err := d.Download(ctx, m, nil)
		if err == nil || !strings.Contains(err.Error(), "refusing redirect") {
			t.Fatalf("%s: err %v", target, err)
		}
		assertNothing(t, d, m)
	}
	// a redirect inside the allowed host is followed
	body := []byte("payload")
	srv, d := serve(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/m/ggml-test.bin" {
			http.Redirect(w, r, "/cdn/blob", http.StatusFound)
			return
		}
		w.Write(body)
	})
	_ = srv
	if _, err := d.Download(ctx, m, nil); err != nil {
		t.Fatal(err)
	}
}

func TestDownload_RejectsPlainHTTPAndForeignBase(t *testing.T) {
	m := testModel([]byte("payload"))
	d := &Downloader{Dir: t.TempDir(), BaseURL: "http://huggingface.co/x"}
	if _, err := d.Download(ctx, m, nil); err == nil || !strings.Contains(err.Error(), "HTTPS") {
		t.Fatalf("err %v", err)
	}
}

func TestDownload_SingleFlight(t *testing.T) {
	body := []byte("payload")
	m := testModel(body)
	started := make(chan struct{})
	release := make(chan struct{})
	_, d := serve(t, func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-release
		w.Write(body)
	})
	errc := make(chan error, 1)
	go func() { _, err := d.Download(ctx, m, nil); errc <- err }()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("download did not start")
	}
	if _, err := d.Download(ctx, m, nil); !errors.Is(err, ErrDownloadRunning) {
		t.Fatalf("second: %v", err)
	}
	close(release)
	if err := <-errc; err != nil {
		t.Fatal(err)
	}
}

func TestCheckCustomModel(t *testing.T) {
	dir := t.TempDir()
	mk := func(name string, head []byte, size int) string {
		p := filepath.Join(dir, name)
		b := make([]byte, size)
		copy(b, head)
		os.WriteFile(p, b, 0o600)
		return p
	}
	if err := CheckCustomModel(mk("a.bin", []byte("lmgg"), 1<<20)); err != nil {
		t.Fatal(err)
	}
	if err := CheckCustomModel(mk("b.gguf", []byte("GGUF"), 2<<20)); err != nil {
		t.Fatal(err)
	}
	if err := CheckCustomModel(mk("c.bin", []byte("RIFF"), 1<<20)); err == nil {
		t.Fatal("random bytes accepted")
	}
	if err := CheckCustomModel(mk("d.bin", []byte("lmgg"), 1000)); err == nil {
		t.Fatal("tiny file accepted")
	}
	if err := CheckCustomModel("a.bin"); err == nil {
		t.Fatal("relative path accepted")
	}
	if err := CheckCustomModel(dir); err == nil {
		t.Fatal("directory accepted")
	}
}
