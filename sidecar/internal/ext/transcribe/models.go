package transcribe

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// ModelInfo is one whisper.cpp model from the pinned catalog.
type ModelInfo struct {
	ID      string `json:"id"`
	File    string `json:"file"`
	SHA256  string `json:"sha256"`
	Size    int64  `json:"size"`
	Speed   string `json:"speed"`   // fastest | fast | medium | slow
	Quality string `json:"quality"` // basic | good | better | best
}

// ModelRevision is the pinned commit of huggingface.co/ggerganov/whisper.cpp. Sizes and
// SHA-256 values below are the LFS metadata of that revision.
const ModelRevision = "5359861c739e955e79d9a303bcbc70fb988958b1"

const modelBaseURL = "https://huggingface.co/ggerganov/whisper.cpp/resolve/" + ModelRevision

// Catalog lists the downloadable models, smallest first.
var Catalog = []ModelInfo{
	{ID: "tiny", File: "ggml-tiny.bin", Size: 77691713, SHA256: "be07e048e1e599ad46341c8d2a135645097a538221678b7acdd1b1919c6e1b21", Speed: "fastest", Quality: "basic"},
	{ID: "base", File: "ggml-base.bin", Size: 147951465, SHA256: "60ed5bc3dd14eea856493d334349b405782ddcaf0028d4b5df4088345fba2efe", Speed: "fast", Quality: "good"},
	{ID: "small", File: "ggml-small.bin", Size: 487601967, SHA256: "1be3a9b2063867b937e64e2ec7483364a79917e157fa98c5d94b5c1fffea987b", Speed: "medium", Quality: "better"},
	{ID: "medium", File: "ggml-medium.bin", Size: 1533763059, SHA256: "6c14d5adee5f86394037b4e4e8b59f1673b6cee10e3cf0b11bbdbee79c156208", Speed: "slow", Quality: "best"},
	{ID: "large-v3-turbo", File: "ggml-large-v3-turbo.bin", Size: 1624555275, SHA256: "1fc70f774d38eb169993ac391eea357ef47c88757ef72ee5943879b7e8e2bc69", Speed: "medium", Quality: "best"},
}

// ModelByID returns the catalog entry with id.
func ModelByID(id string) (ModelInfo, bool) {
	for _, m := range Catalog {
		if m.ID == id {
			return m, true
		}
	}
	return ModelInfo{}, false
}

// ModelURL is the pinned download URL of m.
func ModelURL(m ModelInfo) string { return modelBaseURL + "/" + m.File }

const gib = 1 << 30

// Recommend picks a model for a Mac with ram bytes of memory (0 = unknown).
func Recommend(ram uint64) string {
	switch {
	case ram == 0 || ram < 8*gib:
		return "base"
	case ram < 16*gib:
		return "small"
	default:
		return "large-v3-turbo"
	}
}

// ModelPath is where m lives inside dir.
func ModelPath(dir string, m ModelInfo) string { return filepath.Join(dir, m.File) }

func markerPath(dir string, m ModelInfo) string { return ModelPath(dir, m) + ".ok" }

// Present reports whether m was downloaded and verified into dir: the file has the exact
// size and the marker written after the hash check names the pinned SHA-256.
func Present(dir string, m ModelInfo) bool {
	fi, err := os.Stat(ModelPath(dir, m))
	if err != nil || !fi.Mode().IsRegular() || fi.Size() != m.Size {
		return false
	}
	b, err := os.ReadFile(markerPath(dir, m))
	return err == nil && strings.TrimSpace(string(b)) == m.SHA256
}

// CheckCustomModel checks that path looks like a whisper.cpp model the user picked:
// absolute, a regular file of at least 1 MiB, starting with the ggml or GGUF magic.
func CheckCustomModel(path string) error {
	if !filepath.IsAbs(path) {
		return errors.New("model path must be absolute")
	}
	fi, err := os.Stat(path)
	if err != nil {
		return errors.New("model file not found")
	}
	if !fi.Mode().IsRegular() {
		return errors.New("model path is not a regular file")
	}
	if fi.Size() < 1<<20 {
		return errors.New("model file is too small")
	}
	f, err := os.Open(path)
	if err != nil {
		return errors.New("model file is not readable")
	}
	defer f.Close()
	var magic [4]byte
	if _, err := io.ReadFull(f, magic[:]); err != nil {
		return errors.New("model file is not readable")
	}
	switch string(magic[:]) {
	case "lmgg", "GGUF": // ggml magic 0x67676d6c little-endian, or GGUF
		return nil
	}
	return errors.New("not a whisper.cpp model file")
}

// ErrDownloadRunning is returned when the same model is already being downloaded.
var ErrDownloadRunning = errors.New("transcribe: download already running")

// Downloader fetches catalog models over HTTPS and installs them only after the size and
// SHA-256 match the pinned values.
type Downloader struct {
	Client  *http.Client // nil = a default client; its CheckRedirect is always replaced
	Dir     string       // <home>/models
	BaseURL string       // "" = the pinned huggingface.co revision (tests point it elsewhere)

	mu      sync.Mutex
	running map[string]bool
}

// allowedHost reports whether host may serve model bytes: huggingface.co and its CDN.
func allowedHost(host string) bool {
	host = strings.ToLower(host)
	return host == "huggingface.co" || strings.HasSuffix(host, ".huggingface.co") || strings.HasSuffix(host, ".hf.co")
}

// checkRedirect allows only HTTPS redirects to allowed hosts (plus extra, the BaseURL host).
func checkRedirect(extra string) func(*http.Request, []*http.Request) error {
	return func(req *http.Request, via []*http.Request) error {
		if len(via) >= 10 {
			return errors.New("too many redirects")
		}
		if req.URL.Scheme != "https" {
			return fmt.Errorf("refusing redirect to non-HTTPS URL")
		}
		if h := req.URL.Hostname(); !allowedHost(h) && !(extra != "" && strings.EqualFold(h, extra)) {
			return fmt.Errorf("refusing redirect to host %q", h)
		}
		return nil
	}
}

// Download fetches m into d.Dir and returns its path. progress (may be nil) is called as
// bytes arrive and once at the end with done == total. On any failure, nothing is left at
// the model path and the partial file is removed.
func (d *Downloader) Download(ctx context.Context, m ModelInfo, progress func(done, total int64)) (string, error) {
	d.mu.Lock()
	if d.running == nil {
		d.running = map[string]bool{}
	}
	if d.running[m.ID] {
		d.mu.Unlock()
		return "", ErrDownloadRunning
	}
	d.running[m.ID] = true
	d.mu.Unlock()
	defer func() {
		d.mu.Lock()
		delete(d.running, m.ID)
		d.mu.Unlock()
	}()
	return d.download(ctx, m, progress)
}

func (d *Downloader) download(ctx context.Context, m ModelInfo, progress func(done, total int64)) (string, error) {
	if progress == nil {
		progress = func(int64, int64) {}
	}
	if m.File == "" || filepath.Base(m.File) != m.File || m.Size <= 0 || len(m.SHA256) != 64 {
		return "", errors.New("invalid model entry")
	}
	base := d.BaseURL
	extra := ""
	if base == "" {
		base = modelBaseURL
	}
	u, err := url.Parse(base + "/" + m.File)
	if err != nil || u.Scheme != "https" {
		return "", errors.New("model URL must be HTTPS")
	}
	if !allowedHost(u.Hostname()) {
		if d.BaseURL == "" {
			return "", errors.New("model host not allowed")
		}
		extra = u.Hostname()
	}
	if err := os.MkdirAll(d.Dir, 0o700); err != nil {
		return "", err
	}
	if err := os.Chmod(d.Dir, 0o700); err != nil {
		return "", err
	}

	client := http.Client{}
	if d.Client != nil {
		client = *d.Client
	}
	client.CheckRedirect = checkRedirect(extra)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return "", err
	}
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", fmt.Errorf("download failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("download failed: HTTP %d", resp.StatusCode)
	}
	if resp.ContentLength >= 0 && resp.ContentLength != m.Size {
		return "", fmt.Errorf("download failed: size mismatch (expected %d bytes, server announced %d)", m.Size, resp.ContentLength)
	}

	tmp, err := os.CreateTemp(d.Dir, "."+m.File+".part-*")
	if err != nil {
		return "", err
	}
	tmpName := tmp.Name()
	ok := false
	defer func() {
		if !ok {
			tmp.Close()
			os.Remove(tmpName)
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		return "", err
	}
	h := sha256.New()
	pw := &progressWriter{total: m.Size, fn: progress}
	n, err := io.Copy(io.MultiWriter(tmp, h, pw), io.LimitReader(resp.Body, m.Size+1))
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", fmt.Errorf("download failed: %w", err)
	}
	if n != m.Size {
		return "", fmt.Errorf("download failed: size mismatch (expected %d bytes, got %d)", m.Size, n)
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != m.SHA256 {
		return "", errors.New("download failed: checksum mismatch")
	}
	if err := tmp.Sync(); err != nil {
		return "", err
	}
	if err := tmp.Close(); err != nil {
		return "", err
	}
	dst := ModelPath(d.Dir, m)
	os.Remove(markerPath(d.Dir, m)) // never leave a marker naming an older file
	if err := os.Rename(tmpName, dst); err != nil {
		return "", err
	}
	ok = true
	if err := writeFileAtomic(markerPath(d.Dir, m), []byte(m.SHA256+"\n")); err != nil {
		return "", err
	}
	progress(m.Size, m.Size)
	return dst, nil
}

func writeFileAtomic(path string, b []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	name := f.Name()
	_, err = f.Write(b)
	if err == nil {
		err = f.Chmod(0o600)
	}
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(name, path)
	}
	if err != nil {
		os.Remove(name)
	}
	return err
}

// progressWriter reports progress at most once per MiB (the final call is made by Download).
type progressWriter struct {
	done, last, total int64
	fn                func(done, total int64)
}

func (p *progressWriter) Write(b []byte) (int, error) {
	p.done += int64(len(b))
	if p.done-p.last >= 1<<20 {
		p.last = p.done
		p.fn(p.done, p.total)
	}
	return len(b), nil
}
