package transcribe

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/furkanmeclis/pigeonhole/sidecar/internal/model"
)

// Error codes of a failed job (model.Transcript.Error).
const (
	CodeToolMissing    = "tool_missing"
	CodeModelMissing   = "model_missing"
	CodeTimeout        = "timeout"
	CodeDecodeError    = "decode_error"
	CodeTooLong        = "too_long"
	CodeDownloadFailed = "download_failed"
	CodeInterrupted    = "interrupted"
	CodeCancelled      = "cancelled"
	CodeBusy           = "busy"
)

// JobError is a failed transcription; Code is one of the Code* constants.
type JobError struct {
	Code string
	Err  error // underlying cause, for logs only (never shown to agents)
}

func (e *JobError) Error() string { return "transcription failed: " + e.Code }
func (e *JobError) Unwrap() error { return e.Err }

const (
	maxSegmentS     = 30.0
	minSegmentS     = 0.3
	maxKeyframes    = 12
	wavHeader       = 44
	wavBytesPerS    = 32000 // 16 kHz, mono, 16-bit
	defaultTimeout  = 120 * time.Second
	maxWhisperTime  = 30 * time.Minute
	maxWhisperJSON  = 16 << 20
	defaultThreads  = 4
	defaultKFEveryS = 10
)

// Engine runs ffmpeg and whisper-cli for one transcription job at a time.
type Engine struct {
	Runner  Runner
	Whisper string // absolute path of whisper-cli
	FFmpeg  string // absolute path of ffmpeg
	Model   string // absolute path of the model file
	ModelID string // catalog id or "custom", reported in the transcript
	Threads int    // whisper threads; 0 = 4

	// Timeouts; zero means the default. WhisperTimeout overrides the per-run
	// 120 s + 3 × audio seconds (max 30 min).
	ConvertTimeout  time.Duration
	SilenceTimeout  time.Duration
	KeyframeTimeout time.Duration
	WhisperTimeout  time.Duration
}

// Job is one media file to transcribe.
type Job struct {
	Input          string // absolute path of the downloaded media file
	Kind           string // "audio" | "video"
	Language       string // "auto" or an ISO 639 code
	MaxSeconds     int    // longer media fails with too_long; 0 = no limit
	Keyframes      bool   // video only
	KeyframeEveryS int    // 0 = 10
	KeyframeDir    string // where keyframes go (created 0700); required when Keyframes
}

var langRe = regexp.MustCompile(`^[a-z]{2,3}$`)

func orDefault(d, def time.Duration) time.Duration {
	if d > 0 {
		return d
	}
	return def
}

// Transcribe converts j.Input to 16 kHz mono WAV in a private temp dir and runs whisper on
// it: whole for audio, cut at silences into ≤30 s segments for video (each segment detects
// its own language when the language is auto). The temp dir is always removed.
func (e *Engine) Transcribe(ctx context.Context, j Job) (model.Transcript, error) {
	if !filepath.IsAbs(j.Input) {
		return model.Transcript{}, &JobError{Code: CodeDecodeError, Err: errors.New("input path must be absolute")}
	}
	lang := j.Language
	if !langRe.MatchString(lang) {
		lang = "auto"
	}
	tmpRoot := filepath.Join(e.Runner.Home, "tmp")
	if err := os.MkdirAll(tmpRoot, 0o700); err != nil {
		return model.Transcript{}, &JobError{Code: CodeInterrupted, Err: err}
	}
	tmp, err := os.MkdirTemp(tmpRoot, "tx-*")
	if err != nil {
		return model.Transcript{}, &JobError{Code: CodeInterrupted, Err: err}
	}
	defer os.RemoveAll(tmp)

	wav := filepath.Join(tmp, "audio.wav")
	args := []string{"-nostdin", "-hide_banner", "-loglevel", "error", "-y", "-protocol_whitelist", "file", "-i", j.Input}
	if j.MaxSeconds > 0 {
		args = append(args, "-t", strconv.Itoa(j.MaxSeconds+1))
	}
	args = append(args, "-vn", "-ac", "1", "-ar", "16000", "-c:a", "pcm_s16le", wav)
	if _, _, err := e.Runner.Run(ctx, e.FFmpeg, args, orDefault(e.ConvertTimeout, defaultTimeout)); err != nil {
		return model.Transcript{}, jobErr(err)
	}
	fi, err := os.Stat(wav)
	if err != nil || fi.Size() <= wavHeader {
		return model.Transcript{}, &JobError{Code: CodeDecodeError, Err: errors.New("no audio")}
	}
	os.Chmod(wav, 0o600)
	dur := float64(fi.Size()-wavHeader) / wavBytesPerS
	if j.MaxSeconds > 0 && dur > float64(j.MaxSeconds) {
		return model.Transcript{}, &JobError{Code: CodeTooLong}
	}

	t := model.Transcript{Status: "done", Model: e.ModelID, DurationS: round2(dur)}
	if j.Kind != "video" {
		l, segs, err := e.whisper(ctx, wav, filepath.Join(tmp, "out"), lang, dur, 0)
		if err != nil {
			return model.Transcript{}, err
		}
		t.Text = joinText(segs)
		t.Languages = addLang(nil, l)
		return t, nil
	}

	_, serr, err := e.Runner.Run(ctx, e.FFmpeg, []string{"-nostdin", "-hide_banner", "-protocol_whitelist", "file", "-i", wav,
		"-af", "silencedetect=noise=-35dB:d=0.4", "-f", "null", "-"}, orDefault(e.SilenceTimeout, defaultTimeout))
	if err != nil {
		return model.Transcript{}, jobErr(err)
	}
	for i, p := range planSegments(parseSilences(serr), dur, maxSegmentS) {
		seg := filepath.Join(tmp, fmt.Sprintf("seg-%02d.wav", i+1))
		if _, _, err := e.Runner.Run(ctx, e.FFmpeg, []string{"-nostdin", "-hide_banner", "-loglevel", "error", "-y",
			"-ss", fmtS(p[0]), "-t", fmtS(p[1] - p[0]), "-protocol_whitelist", "file", "-i", wav, "-c", "copy", seg}, orDefault(e.ConvertTimeout, defaultTimeout)); err != nil {
			return model.Transcript{}, jobErr(err)
		}
		os.Chmod(seg, 0o600)
		l, segs, err := e.whisper(ctx, seg, strings.TrimSuffix(seg, ".wav"), lang, p[1]-p[0], p[0])
		if err != nil {
			return model.Transcript{}, err
		}
		for k := range segs {
			if segs[k].End > p[1] {
				segs[k].End = round2(p[1])
			}
		}
		t.Segments = append(t.Segments, segs...)
		if len(segs) > 0 {
			t.Languages = addLang(t.Languages, l)
		}
	}
	t.Text = joinText(t.Segments)
	if j.Keyframes && j.KeyframeDir != "" {
		t.Keyframes = e.keyframes(ctx, j)
	}
	return t, nil
}

// whisper runs whisper-cli on wav and parses <of>.json; offset shifts segment times.
func (e *Engine) whisper(ctx context.Context, wav, of, lang string, dur, offset float64) (string, []model.Segment, error) {
	threads := e.Threads
	if threads <= 0 {
		threads = defaultThreads
	}
	timeout := e.WhisperTimeout
	if timeout <= 0 {
		timeout = defaultTimeout + time.Duration(3*dur*float64(time.Second))
		if timeout > maxWhisperTime {
			timeout = maxWhisperTime
		}
	}
	if _, _, err := e.Runner.Run(ctx, e.Whisper, []string{"-m", e.Model, "-f", wav, "-l", lang,
		"-t", strconv.Itoa(threads), "-np", "-oj", "-of", of}, timeout); err != nil {
		return "", nil, jobErr(err)
	}
	b, err := readCapped(of+".json", maxWhisperJSON)
	if err != nil {
		return "", nil, &JobError{Code: CodeDecodeError, Err: err}
	}
	l, segs, err := parseWhisperJSON(b, offset)
	if err != nil {
		return "", nil, &JobError{Code: CodeDecodeError, Err: err}
	}
	if lang != "auto" {
		l = lang
	}
	for i := range segs {
		segs[i].Lang = l
	}
	return l, segs, nil
}

// keyframes extracts at most 12 frames (scene changes plus one every N seconds). Failure is
// not fatal: the transcript is still delivered, without keyframes.
func (e *Engine) keyframes(ctx context.Context, j Job) []model.Keyframe {
	every := j.KeyframeEveryS
	if every <= 0 {
		every = defaultKFEveryS
	}
	if err := os.MkdirAll(j.KeyframeDir, 0o700); err != nil {
		return nil
	}
	os.Chmod(j.KeyframeDir, 0o700)
	clear := func() {
		es, _ := os.ReadDir(j.KeyframeDir)
		for _, x := range es {
			os.Remove(filepath.Join(j.KeyframeDir, x.Name()))
		}
	}
	clear()
	filter := "select='gt(scene\\,0.4)+isnan(prev_selected_t)+gte(t-prev_selected_t\\," + strconv.Itoa(every) + ")',showinfo"
	_, serr, err := e.Runner.Run(ctx, e.FFmpeg, []string{"-nostdin", "-hide_banner", "-protocol_whitelist", "file", "-i", j.Input, "-vf", filter,
		"-fps_mode", "vfr", "-frames:v", strconv.Itoa(maxKeyframes), "-q:v", "4", filepath.Join(j.KeyframeDir, "%02d.jpg")},
		orDefault(e.KeyframeTimeout, defaultTimeout))
	if err != nil {
		clear()
		return nil
	}
	times := parsePTSTimes(serr)
	es, _ := os.ReadDir(j.KeyframeDir)
	var names []string
	for _, x := range es {
		if x.Type().IsRegular() && strings.HasSuffix(x.Name(), ".jpg") {
			names = append(names, x.Name())
		} else {
			os.RemoveAll(filepath.Join(j.KeyframeDir, x.Name()))
		}
	}
	sort.Strings(names)
	var out []model.Keyframe
	for i, n := range names {
		p := filepath.Join(j.KeyframeDir, n)
		want := fmt.Sprintf("%02d.jpg", i+1)
		if i >= maxKeyframes || n != want {
			os.Remove(p)
			continue
		}
		os.Chmod(p, 0o600)
		k := model.Keyframe{Index: i + 1}
		if i < len(times) {
			k.AtS = round2(times[i])
		}
		out = append(out, k)
	}
	return out
}

func jobErr(err error) error {
	var ee *ExitError
	switch {
	case errors.Is(err, ErrTimeout):
		return &JobError{Code: CodeTimeout, Err: err}
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return &JobError{Code: CodeCancelled, Err: err}
	case errors.As(err, &ee):
		return &JobError{Code: CodeDecodeError, Err: err}
	default: // could not start the binary at all
		return &JobError{Code: CodeToolMissing, Err: err}
	}
}

func readCapped(path string, max int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, max+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > max {
		return nil, errors.New("whisper output too large")
	}
	return b, nil
}

func joinText(segs []model.Segment) string {
	parts := make([]string, 0, len(segs))
	for _, s := range segs {
		if s.Text != "" {
			parts = append(parts, s.Text)
		}
	}
	return strings.Join(parts, " ")
}

func addLang(langs []string, l string) []string {
	if l == "" {
		return langs
	}
	for _, x := range langs {
		if x == l {
			return langs
		}
	}
	return append(langs, l)
}

func round2(f float64) float64 {
	return float64(int64(f*100+0.5)) / 100
}

func fmtS(f float64) string { return strconv.FormatFloat(f, 'f', 3, 64) }

type silence struct{ Start, End float64 }

var (
	silStartRe = regexp.MustCompile(`silence_start:\s*(-?[0-9.]+)`)
	silEndRe   = regexp.MustCompile(`silence_end:\s*(-?[0-9.]+)`)
	ptsTimeRe  = regexp.MustCompile(`pts_time:\s*(-?[0-9.]+)`)
)

// parseSilences reads ffmpeg silencedetect lines; a start without an end is ignored.
func parseSilences(stderr []byte) []silence {
	var out []silence
	start, open := 0.0, false
	for _, line := range bytes.Split(stderr, []byte("\n")) {
		if m := silStartRe.FindSubmatch(line); m != nil {
			if v, err := strconv.ParseFloat(string(m[1]), 64); err == nil {
				start, open = v, true
			}
		}
		if m := silEndRe.FindSubmatch(line); m != nil && open {
			if v, err := strconv.ParseFloat(string(m[1]), 64); err == nil && v >= start {
				out = append(out, silence{Start: max(start, 0), End: v})
			}
			open = false
		}
	}
	return out
}

func parsePTSTimes(stderr []byte) []float64 {
	var out []float64
	for _, m := range ptsTimeRe.FindAllSubmatch(stderr, -1) {
		if v, err := strconv.ParseFloat(string(m[1]), 64); err == nil {
			out = append(out, v)
		}
	}
	return out
}

// planSegments cuts [0, total] into pieces of at most max seconds. Each cut is the midpoint of
// the last silence whose midpoint lies in (start, start+max], or a hard cut at start+max when
// there is none. Pieces shorter than 0.3 s are dropped.
func planSegments(silences []silence, total, maxLen float64) [][2]float64 {
	var out [][2]float64
	add := func(a, b float64) {
		if b-a >= minSegmentS {
			out = append(out, [2]float64{a, b})
		}
	}
	start := 0.0
	for total-start > maxLen {
		cut := start + maxLen
		for _, s := range silences {
			if mid := (s.Start + s.End) / 2; mid > start && mid <= start+maxLen {
				cut = mid
			}
		}
		add(start, cut)
		start = cut
	}
	add(start, total)
	return out
}

type whisperOut struct {
	Result struct {
		Language string `json:"language"`
	} `json:"result"`
	Transcription []struct {
		Offsets struct {
			From int64 `json:"from"`
			To   int64 `json:"to"`
		} `json:"offsets"`
		Text string `json:"text"`
	} `json:"transcription"`
}

// parseWhisperJSON reads whisper-cli -oj output; offsets (ms) are shifted by offset seconds
// and texts trimmed. Empty pieces are left out.
func parseWhisperJSON(b []byte, offset float64) (string, []model.Segment, error) {
	var w whisperOut
	if err := json.Unmarshal(b, &w); err != nil {
		return "", nil, fmt.Errorf("whisper json: %w", err)
	}
	var segs []model.Segment
	for _, x := range w.Transcription {
		txt := strings.TrimSpace(x.Text)
		if txt == "" {
			continue
		}
		segs = append(segs, model.Segment{
			Start: round2(offset + float64(x.Offsets.From)/1000),
			End:   round2(offset + float64(x.Offsets.To)/1000),
			Lang:  w.Result.Language,
			Text:  txt,
		})
	}
	return w.Result.Language, segs, nil
}
