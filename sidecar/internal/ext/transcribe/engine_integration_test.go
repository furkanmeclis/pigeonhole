package transcribe

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestIntegration_RealWhisper runs the real tools. Opt in with PIGEONHOLE_IT_WHISPER=1 and
// PIGEONHOLE_IT_MODEL=<path to a ggml model>; needs whisper-cli, ffmpeg and macOS say.
func TestIntegration_RealWhisper(t *testing.T) {
	if os.Getenv("PIGEONHOLE_IT_WHISPER") != "1" {
		t.Skip("set PIGEONHOLE_IT_WHISPER=1 to run")
	}
	modelPath := os.Getenv("PIGEONHOLE_IT_MODEL")
	if modelPath == "" {
		t.Skip("set PIGEONHOLE_IT_MODEL")
	}
	const say = "/usr/bin/say"
	if _, err := os.Stat(say); err != nil {
		t.Skip("no /usr/bin/say")
	}
	home := fakeHome(t)
	r := Runner{Home: home}
	d := Discover(ctx, r, "", "")
	if !d.Whisper.Found || !d.FFmpeg.Found {
		t.Skipf("tools missing: %s", d.InstallCommand)
	}
	sample := filepath.Join(home, "s.aiff")
	if _, _, err := r.Run(ctx, say, []string{"-o", sample, "Pigeonhole transcription test"}, probeTimeout); err != nil {
		t.Fatal(err)
	}
	e := &Engine{Runner: r, Whisper: d.Whisper.Path, FFmpeg: d.FFmpeg.Path, Model: modelPath, ModelID: "custom"}
	tr, err := e.Transcribe(ctx, Job{Input: sample, Kind: "audio", Language: "auto", MaxSeconds: 600})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.ToLower(tr.Text), "transcription") {
		t.Fatalf("text %q", tr.Text)
	}
}
