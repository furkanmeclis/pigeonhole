package transcribe

import (
	"context"
	"errors"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/furkanmeclis/pigeonhole/sidecar/internal/model"
)

func near(a, b float64) bool { return math.Abs(a-b) < 0.01 }

func samePlan(got, want [][2]float64) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if !near(got[i][0], want[i][0]) || !near(got[i][1], want[i][1]) {
			return false
		}
	}
	return true
}

func TestPlanSegments(t *testing.T) {
	got := planSegments([]silence{{12, 12.6}, {40, 41}, {70, 70.4}}, 85, 30)
	want := [][2]float64{{0, 12.3}, {12.3, 40.5}, {40.5, 70.2}, {70.2, 85}}
	if !samePlan(got, want) {
		t.Fatalf("got %v", got)
	}
}

func TestPlanSegments_NoSilenceHardCuts(t *testing.T) {
	if got := planSegments(nil, 65, 30); !samePlan(got, [][2]float64{{0, 30}, {30, 60}, {60, 65}}) {
		t.Fatalf("got %v", got)
	}
	// short tail dropped, short media is one piece
	if got := planSegments(nil, 60.2, 30); !samePlan(got, [][2]float64{{0, 30}, {30, 60}}) {
		t.Fatalf("got %v", got)
	}
	if got := planSegments([]silence{{5, 6}}, 20, 30); !samePlan(got, [][2]float64{{0, 20}}) {
		t.Fatalf("got %v", got)
	}
}

func TestParseSilences(t *testing.T) {
	in := []byte("[silencedetect @ 0x1] silence_start: 12.0\n[silencedetect @ 0x1] silence_end: 12.6 | silence_duration: 0.6\n" +
		"[silencedetect @ 0x1] silence_start: -0.01\n[silencedetect @ 0x1] silence_end: 0.5 | silence_duration: 0.5\n" +
		"[silencedetect @ 0x1] silence_start: 80\n")
	got := parseSilences(in)
	if !reflect.DeepEqual(got, []silence{{12, 12.6}, {0, 0.5}}) {
		t.Fatalf("got %v", got)
	}
}

func TestParseWhisperJSON_Offsets(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("testdata", "whisper-segments.json"))
	if err != nil {
		t.Fatal(err)
	}
	lang, segs, err := parseWhisperJSON(b, 12.3)
	if err != nil || lang != "en" || len(segs) != 2 {
		t.Fatalf("lang=%q segs=%+v err=%v", lang, segs, err)
	}
	if !near(segs[0].Start, 13.8) || !near(segs[0].End, 16.3) || segs[0].Text != "Hello there." || segs[1].Text != "How are you?" || segs[0].Lang != "en" {
		t.Fatalf("%+v", segs)
	}
	if _, _, err := parseWhisperJSON([]byte("{"), 0); err == nil {
		t.Fatal("bad json accepted")
	}
}

type fixture struct {
	home string
	eng  *Engine
	in   string
}

func newFixture(t *testing.T) fixture {
	t.Helper()
	home := fakeHome(t)
	in := filepath.Join(home, "media.ogg")
	os.WriteFile(in, []byte("ogg"), 0o600)
	return fixture{home: home, in: in, eng: &Engine{Runner: Runner{Home: home}, Whisper: fake(t, "fake-whisper-cli"),
		FFmpeg: fake(t, "fake-ffmpeg"), Model: filepath.Join(home, "models", "ggml-base.bin"), ModelID: "base"}}
}

func (f fixture) assertNoTemp(t *testing.T) {
	t.Helper()
	es, _ := os.ReadDir(filepath.Join(f.home, "tmp"))
	for _, e := range es {
		if strings.HasPrefix(e.Name(), "tx-") {
			t.Fatalf("temp dir left: %s", e.Name())
		}
	}
}

func jobCode(err error) string {
	var je *JobError
	if errors.As(err, &je) {
		return je.Code
	}
	return ""
}

func TestEngine_AudioFakeTools(t *testing.T) {
	f := newFixture(t)
	tr, err := f.eng.Transcribe(ctx, Job{Input: f.in, Kind: "audio", Language: "auto", MaxSeconds: 600})
	if err != nil {
		t.Fatal(err)
	}
	want := model.Transcript{Status: "done", Text: "Merhaba dünya", Languages: []string{"tr"}, Model: "base", DurationS: 5}
	if !reflect.DeepEqual(tr, want) {
		t.Fatalf("got %+v", tr)
	}
	args, _ := os.ReadFile(filepath.Join(f.home, "whisper-ran"))
	if !strings.Contains(string(args), "-l auto") || !strings.Contains(string(args), "-m "+f.eng.Model) || !strings.Contains(string(args), "-oj") {
		t.Fatalf("whisper args %q", args)
	}
	calls, _ := os.ReadFile(filepath.Join(f.home, "ffmpeg-calls"))
	if !strings.Contains(string(calls), "-t 601 -vn -ac 1 -ar 16000 -c:a pcm_s16le") {
		t.Fatalf("ffmpeg args %q", calls)
	}
	f.assertNoTemp(t)
}

func TestEngine_FixedLanguagePassedThrough(t *testing.T) {
	f := newFixture(t)
	tr, err := f.eng.Transcribe(ctx, Job{Input: f.in, Kind: "audio", Language: "de", MaxSeconds: 600})
	if err != nil || !reflect.DeepEqual(tr.Languages, []string{"de"}) {
		t.Fatalf("tr=%+v err=%v", tr, err)
	}
	// anything that is not a language code falls back to auto
	f.eng.Transcribe(ctx, Job{Input: f.in, Kind: "audio", Language: "-x --flag", MaxSeconds: 600})
	args, _ := os.ReadFile(filepath.Join(f.home, "whisper-ran"))
	if lines := strings.Split(strings.TrimSpace(string(args)), "\n"); len(lines) != 2 || !strings.Contains(lines[0], "-l de") || !strings.Contains(lines[1], "-l auto") {
		t.Fatalf("whisper args %q", args)
	}
}

func TestEngine_TooLong(t *testing.T) {
	f := newFixture(t)
	fakeEnv(t, f.home, "ffmpeg", "FAKE_WAV_SECONDS=700\n")
	_, err := f.eng.Transcribe(ctx, Job{Input: f.in, Kind: "audio", Language: "auto", MaxSeconds: 600})
	if jobCode(err) != CodeTooLong {
		t.Fatalf("err %v", err)
	}
	if _, err := os.Stat(filepath.Join(f.home, "whisper-ran")); !os.IsNotExist(err) {
		t.Fatal("whisper must not run")
	}
	f.assertNoTemp(t)
}

func TestEngine_WhisperExitIsDecodeError(t *testing.T) {
	f := newFixture(t)
	fakeEnv(t, f.home, "whisper-cli", "FAKE_EXIT=1\n")
	_, err := f.eng.Transcribe(ctx, Job{Input: f.in, Kind: "audio", Language: "auto", MaxSeconds: 600})
	if jobCode(err) != CodeDecodeError {
		t.Fatalf("err %v", err)
	}
	f.assertNoTemp(t)
}

func TestEngine_FFmpegExitIsDecodeError(t *testing.T) {
	f := newFixture(t)
	fakeEnv(t, f.home, "ffmpeg", "FAKE_EXIT=1\n")
	if _, err := f.eng.Transcribe(ctx, Job{Input: f.in, Kind: "audio", Language: "auto", MaxSeconds: 600}); jobCode(err) != CodeDecodeError {
		t.Fatalf("err %v", err)
	}
}

func TestEngine_TimeoutCode(t *testing.T) {
	f := newFixture(t)
	fakeEnv(t, f.home, "whisper-cli", "FAKE_SLEEP=10\n")
	f.eng.WhisperTimeout = 300 * time.Millisecond
	start := time.Now()
	_, err := f.eng.Transcribe(ctx, Job{Input: f.in, Kind: "audio", Language: "auto", MaxSeconds: 600})
	if jobCode(err) != CodeTimeout || time.Since(start) > 5*time.Second {
		t.Fatalf("err %v after %v", err, time.Since(start))
	}
	f.assertNoTemp(t)
}

func TestEngine_CancelCode(t *testing.T) {
	f := newFixture(t)
	fakeEnv(t, f.home, "whisper-cli", "FAKE_SLEEP=10\n")
	c, cancel := context.WithCancel(ctx)
	time.AfterFunc(300*time.Millisecond, cancel)
	if _, err := f.eng.Transcribe(c, Job{Input: f.in, Kind: "audio", Language: "auto", MaxSeconds: 600}); jobCode(err) != CodeCancelled {
		t.Fatalf("err %v", err)
	}
}

func TestEngine_ToolMissing(t *testing.T) {
	f := newFixture(t)
	f.eng.FFmpeg = filepath.Join(f.home, "no-such-ffmpeg")
	if _, err := f.eng.Transcribe(ctx, Job{Input: f.in, Kind: "audio", Language: "auto", MaxSeconds: 600}); jobCode(err) != CodeToolMissing {
		t.Fatalf("err %v", err)
	}
}

func TestEngine_VideoSegmentsAndLanguages(t *testing.T) {
	f := newFixture(t)
	fakeEnv(t, f.home, "ffmpeg", "FAKE_WAV_SECONDS=45\nFAKE_SILENCE='[silencedetect @ 0x0] silence_start: 19.8\\n[silencedetect @ 0x0] silence_end: 20.2'\n")
	fakeEnv(t, f.home, "whisper-cli", "FAKE_LANGS='tr en'\n")
	tr, err := f.eng.Transcribe(ctx, Job{Input: f.in, Kind: "video", Language: "auto", MaxSeconds: 600})
	if err != nil {
		t.Fatal(err)
	}
	if len(tr.Segments) != 2 || !reflect.DeepEqual(tr.Languages, []string{"tr", "en"}) {
		t.Fatalf("%+v", tr)
	}
	s0, s1 := tr.Segments[0], tr.Segments[1]
	if !near(s0.Start, 0) || !near(s0.End, 2) || s0.Lang != "tr" || !near(s1.Start, 20) || !near(s1.End, 22) || s1.Lang != "en" {
		t.Fatalf("%+v", tr.Segments)
	}
	if tr.Text != "Merhaba dünya Merhaba dünya" || tr.DurationS != 45 || tr.Keyframes != nil {
		t.Fatalf("%+v", tr)
	}
	calls, _ := os.ReadFile(filepath.Join(f.home, "ffmpeg-calls"))
	if !strings.Contains(string(calls), "-ss 0.000 -t 20.000") || !strings.Contains(string(calls), "-ss 20.000 -t 25.000") {
		t.Fatalf("cuts %q", calls)
	}
	f.assertNoTemp(t)
}

func TestEngine_KeyframesCapped(t *testing.T) {
	f := newFixture(t)
	fakeEnv(t, f.home, "ffmpeg", "FAKE_FRAMES=20\n")
	kf := filepath.Join(f.home, "media", "chat", "m1.kf")
	tr, err := f.eng.Transcribe(ctx, Job{Input: f.in, Kind: "video", Language: "auto", MaxSeconds: 600, Keyframes: true, KeyframeEveryS: 5, KeyframeDir: kf})
	if err != nil {
		t.Fatal(err)
	}
	if len(tr.Keyframes) != 12 || tr.Keyframes[0] != (model.Keyframe{Index: 1, AtS: 10.5}) || tr.Keyframes[11].Index != 12 {
		t.Fatalf("%+v", tr.Keyframes)
	}
	es, _ := os.ReadDir(kf)
	if len(es) != 12 {
		t.Fatalf("%d files", len(es))
	}
	for _, e := range es {
		fi, _ := e.Info()
		if runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
			t.Fatalf("%s mode %v", e.Name(), fi.Mode())
		}
	}
	if di, _ := os.Stat(kf); runtime.GOOS != "windows" && di.Mode().Perm() != 0o700 {
		t.Fatalf("dir mode %v", di.Mode())
	}
	calls, _ := os.ReadFile(filepath.Join(f.home, "ffmpeg-calls"))
	if !strings.Contains(string(calls), `gte(t-prev_selected_t\,5)',showinfo -fps_mode vfr -frames:v 12`) {
		t.Fatalf("keyframe args %q", calls)
	}
}

func TestEngine_TempDirRemoved(t *testing.T) {
	f := newFixture(t)
	if _, err := f.eng.Transcribe(ctx, Job{Input: f.in, Kind: "video", Language: "auto", MaxSeconds: 600}); err != nil {
		t.Fatal(err)
	}
	f.assertNoTemp(t)
	fakeEnv(t, f.home, "whisper-cli", "FAKE_EXIT=2\n")
	if _, err := f.eng.Transcribe(ctx, Job{Input: f.in, Kind: "video", Language: "auto", MaxSeconds: 600}); err == nil {
		t.Fatal("want failure")
	}
	f.assertNoTemp(t)
	if fi, err := os.Stat(filepath.Join(f.home, "tmp")); err != nil || (runtime.GOOS != "windows" && fi.Mode().Perm() != 0o700) {
		t.Fatalf("tmp root %v %v", fi, err)
	}
}

// With a real ffmpeg on the machine, the fixed argv for conversion, silence detection,
// segment cuts and keyframes must be accepted by it (whisper stays a fake).
func TestEngine_RealFFmpegArgv(t *testing.T) {
	ff, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not installed")
	}
	ff, _ = filepath.Abs(ff)
	f := newFixture(t)
	f.eng.FFmpeg = ff
	in := filepath.Join(f.home, "v.mp4")
	if out, err := exec.Command(ff, "-nostdin", "-hide_banner", "-loglevel", "error", "-y",
		"-f", "lavfi", "-i", "testsrc=duration=4:size=160x120:rate=10", "-f", "lavfi", "-i", "sine=frequency=440:duration=4",
		"-c:v", "mpeg4", "-c:a", "aac", "-shortest", in).CombinedOutput(); err != nil {
		t.Skipf("cannot make a sample video: %v %s", err, out)
	}
	kf := filepath.Join(f.home, "media", "c", "v.kf")
	tr, err := f.eng.Transcribe(ctx, Job{Input: in, Kind: "video", Language: "auto", MaxSeconds: 600, Keyframes: true, KeyframeEveryS: 5, KeyframeDir: kf})
	if err != nil {
		t.Fatal(err)
	}
	if tr.DurationS < 3.5 || tr.DurationS > 4.5 || len(tr.Segments) != 1 || len(tr.Keyframes) == 0 {
		t.Fatalf("%+v", tr)
	}
	f.assertNoTemp(t)
}

// Every ffmpeg run limits its input to local files: a playlist-style input cannot make it
// open URLs or other protocols.
func TestEngine_FFmpegInputsFileProtocolOnly(t *testing.T) {
	f := newFixture(t)
	kf := filepath.Join(f.home, "media", "c", "v.kf")
	fakeEnv(t, f.home, "ffmpeg", "FAKE_SILENCE='[silencedetect @ 0x0] silence_start: 10.0\\n[silencedetect @ 0x0] silence_end: 10.5 | silence_duration: 0.5'\nFAKE_WAV_SECONDS=20\n")
	if _, err := f.eng.Transcribe(ctx, Job{Input: f.in, Kind: "video", Language: "auto", MaxSeconds: 600, Keyframes: true, KeyframeEveryS: 5, KeyframeDir: kf}); err != nil {
		t.Fatal(err)
	}
	calls, _ := os.ReadFile(filepath.Join(f.home, "ffmpeg-calls"))
	lines := strings.Split(strings.TrimSpace(string(calls)), "\n")
	runs := 0
	for _, l := range lines {
		if l == "-version" {
			continue
		}
		runs++
		if strings.Count(l, " -i ") != strings.Count(l, "-protocol_whitelist file -i ") {
			t.Fatalf("input without the file-only whitelist: %q", l)
		}
	}
	if runs < 3 {
		t.Fatalf("only %d ffmpeg runs: %q", runs, calls)
	}
}
