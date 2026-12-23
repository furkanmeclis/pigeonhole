package transcribe

import (
	"context"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/furkanmeclis/pigeonhole/sidecar/internal/ext"
)

type memSettings map[string]string

func (m memSettings) GetSetting(_ context.Context, k string) (string, bool, error) {
	v, ok := m[k]
	return v, ok, nil
}

func (m memSettings) SetSetting(_ context.Context, k, v string) error { m[k] = v; return nil }

var _ ext.Settings = memSettings{}

func TestConfig_DefaultsOff(t *testing.T) {
	c := Load(ctx, memSettings{})
	if c.Enabled || c.Language != "auto" || c.MaxSeconds != 600 || c.Concurrency != 1 || !c.Video || c.Keyframes || c.KeyframeEveryS != 10 {
		t.Fatalf("%+v", c)
	}
	if c.Model != Recommend(RAMBytes()) || c.Projects != nil {
		t.Fatalf("%+v", c)
	}
	if err := c.Validate(); err != nil {
		t.Fatalf("defaults invalid: %v", err)
	}
}

func TestConfig_CorruptJSONFailsClosed(t *testing.T) {
	if c := Load(ctx, memSettings{SettingKey: "{"}); c.Enabled {
		t.Fatal("corrupt config must be off")
	}
	// valid JSON with an invalid value also fails closed
	if c := Load(ctx, memSettings{SettingKey: `{"enabled":true,"concurrency":99}`}); c.Enabled || c.Concurrency != 1 {
		t.Fatalf("%+v", c)
	}
	// missing fields keep their defaults
	c := Load(ctx, memSettings{SettingKey: `{"enabled":true,"language":"tr"}`})
	if !c.Enabled || c.Language != "tr" || c.MaxSeconds != 600 || !c.Video {
		t.Fatalf("%+v", c)
	}
}

func TestConfig_Validate(t *testing.T) {
	for _, tc := range []struct {
		name string
		mod  func(*Config)
		want string // "" = valid
	}{
		{"lang english", func(c *Config) { c.Language = "english" }, "language:"},
		{"lang tr", func(c *Config) { c.Language = "tr" }, ""},
		{"lang auto", func(c *Config) { c.Language = "auto" }, ""},
		{"max 5", func(c *Config) { c.MaxSeconds = 5 }, "max_seconds: must be 10..3600"},
		{"max 3601", func(c *Config) { c.MaxSeconds = 3601 }, "max_seconds:"},
		{"conc 5", func(c *Config) { c.Concurrency = 5 }, "concurrency:"},
		{"conc 0", func(c *Config) { c.Concurrency = 0 }, "concurrency:"},
		{"model huge", func(c *Config) { c.Model = "huge" }, "model:"},
		{"custom no path", func(c *Config) { c.Model = "custom" }, "model_path:"},
		{"custom rel path", func(c *Config) { c.Model, c.ModelPath = "custom", "m.bin" }, "model_path:"},
		{"custom abs", func(c *Config) { c.Model, c.ModelPath = "custom", absPath("/x/m.bin") }, ""},
		{"whisper rel", func(c *Config) { c.WhisperPath = "relative" }, "whisper_path:"},
		{"ffmpeg rel", func(c *Config) { c.FFmpegPath = "bin/ffmpeg" }, "ffmpeg_path:"},
		{"ffmpeg abs", func(c *Config) { c.FFmpegPath = absPath("/opt/homebrew/bin/ffmpeg") }, ""},
		{"kf 4", func(c *Config) { c.KeyframeEveryS = 4 }, "keyframe_every_s:"},
		{"kf 121", func(c *Config) { c.KeyframeEveryS = 121 }, "keyframe_every_s:"},
		{"empty project", func(c *Config) { c.Projects = []string{""} }, "projects:"},
	} {
		c := Default()
		tc.mod(&c)
		err := c.Validate()
		if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.HasPrefix(err.Error(), tc.want)) {
			t.Errorf("%s: err=%v want %q", tc.name, err, tc.want)
		}
	}
}

func TestConfig_SaveValidatesAndRoundTrips(t *testing.T) {
	s := memSettings{}
	bad := Default()
	bad.MaxSeconds = 1
	if err := Save(ctx, s, bad); err == nil || len(s) != 0 {
		t.Fatalf("invalid config saved: %v %v", err, s)
	}
	c := Default()
	c.Enabled, c.Projects, c.Language = true, []string{"p1"}, "en"
	if err := Save(ctx, s, c); err != nil {
		t.Fatal(err)
	}
	got := Load(ctx, s)
	if !got.Enabled || len(got.Projects) != 1 || got.Projects[0] != "p1" || got.Language != "en" {
		t.Fatalf("%+v", got)
	}
}

func TestConfig_Applies(t *testing.T) {
	c := Default()
	c.Enabled = true
	if !c.Applies([]string{"p1"}) {
		t.Fatal("all projects")
	}
	if c.Applies(nil) {
		t.Fatal("no project never applies")
	}
	c.Projects = []string{"p2"}
	if c.Applies([]string{"p1"}) || !c.Applies([]string{"p1", "p2"}) {
		t.Fatal("selected projects")
	}
	c.Enabled = false
	if c.Applies([]string{"p2"}) {
		t.Fatal("disabled")
	}
}

// absPath is a slash path made absolute on this OS (C:\x\m.bin on Windows).
func absPath(p string) string {
	if runtime.GOOS == "windows" {
		return `C:` + filepath.FromSlash(p)
	}
	return p
}
