package transcribe

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"

	"github.com/furkanmeclis/pigeonhole/sidecar/internal/ext"
)

// SettingKey is where the transcription configuration is stored (JSON).
var SettingKey = ext.SettingKey("transcribe")

// Config is the transcription extension's configuration.
type Config struct {
	Enabled        bool     `json:"enabled"`          // default false
	Projects       []string `json:"projects"`         // empty = all projects
	Language       string   `json:"language"`         // "auto" (default) or ^[a-z]{2,3}$
	MaxSeconds     int      `json:"max_seconds"`      // 10..3600, default 600
	Model          string   `json:"model"`            // catalog id or "custom"; default Recommend(RAMBytes())
	ModelPath      string   `json:"model_path"`       // only for "custom"
	WhisperPath    string   `json:"whisper_path"`     // "" = auto
	FFmpegPath     string   `json:"ffmpeg_path"`      // "" = auto
	Concurrency    int      `json:"concurrency"`      // 1..4, default 1
	Video          bool     `json:"video"`            // default true
	Keyframes      bool     `json:"keyframes"`        // default false
	KeyframeEveryS int      `json:"keyframe_every_s"` // 5..120, default 10
}

// Default is the configuration of a fresh install: off.
func Default() Config {
	return Config{Language: "auto", MaxSeconds: 600, Model: Recommend(RAMBytes()), Concurrency: 1, Video: true, KeyframeEveryS: 10}
}

// Load reads the stored configuration. Missing fields keep their defaults; a missing,
// unreadable, corrupt or invalid configuration yields Default() (disabled: fail closed).
func Load(ctx context.Context, s ext.Settings) Config {
	v, ok, err := s.GetSetting(ctx, SettingKey)
	if err != nil || !ok {
		return Default()
	}
	c := Default()
	if json.Unmarshal([]byte(v), &c) != nil || c.Validate() != nil {
		return Default()
	}
	return c
}

// Save validates c and stores it.
func Save(ctx context.Context, s ext.Settings, c Config) error {
	if err := c.Validate(); err != nil {
		return err
	}
	b, err := json.Marshal(c)
	if err != nil {
		return err
	}
	return s.SetSetting(ctx, SettingKey, string(b))
}

// Validate returns the first problem as "field: reason". Paths are checked for form only
// (absolute); whether they exist and run is checked when the configuration is changed.
func (c Config) Validate() error {
	for _, p := range c.Projects {
		if p == "" || len(p) > 128 {
			return errors.New("projects: invalid project id")
		}
	}
	if c.Language != "auto" && !langRe.MatchString(c.Language) {
		return errors.New("language: must be auto or a 2-3 letter language code")
	}
	if c.MaxSeconds < 10 || c.MaxSeconds > 3600 {
		return errors.New("max_seconds: must be 10..3600")
	}
	if c.Model == "custom" {
		if c.ModelPath == "" || !filepath.IsAbs(c.ModelPath) {
			return errors.New("model_path: must be an absolute path for a custom model")
		}
	} else if _, ok := ModelByID(c.Model); !ok {
		return errors.New("model: unknown model")
	} else if c.ModelPath != "" && !filepath.IsAbs(c.ModelPath) {
		return errors.New("model_path: must be absolute")
	}
	if c.WhisperPath != "" && !filepath.IsAbs(c.WhisperPath) {
		return errors.New("whisper_path: must be absolute")
	}
	if c.FFmpegPath != "" && !filepath.IsAbs(c.FFmpegPath) {
		return errors.New("ffmpeg_path: must be absolute")
	}
	if c.Concurrency < 1 || c.Concurrency > 4 {
		return errors.New("concurrency: must be 1..4")
	}
	if c.KeyframeEveryS < 5 || c.KeyframeEveryS > 120 {
		return errors.New("keyframe_every_s: must be 5..120")
	}
	return nil
}

// Applies reports whether transcription runs for a chat in projectIDs: enabled, and either
// all projects are selected or at least one of projectIDs is.
func (c Config) Applies(projectIDs []string) bool {
	if !c.Enabled || len(projectIDs) == 0 {
		return false
	}
	if len(c.Projects) == 0 {
		return true
	}
	for _, p := range projectIDs {
		for _, q := range c.Projects {
			if p == q {
				return true
			}
		}
	}
	return false
}
