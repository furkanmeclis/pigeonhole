// Package ext is Pigeonhole's internal extension registry. Extensions are features that need
// external tools or models (today: transcription). They are built in, each is off by default, and its settings live in the settings table under "ext_<id>".
package ext

import (
	"context"
	"encoding/json"
)

// Settings is the key/value store extensions keep their configuration in (*store.DB).
type Settings interface {
	GetSetting(ctx context.Context, key string) (string, bool, error)
	SetSetting(ctx context.Context, key, value string) error
}

// Info describes one built-in extension.
type Info struct {
	ID      string `json:"id"`
	Enabled bool   `json:"enabled"`
	Version string `json:"version"`
}

// builtins lists every extension; the order is the display order.
var builtins = []Info{{ID: "transcribe", Version: "1"}}

// SettingKey is the settings key holding the JSON configuration of extension id.
func SettingKey(id string) string { return "ext_" + id }

// List returns the built-in extensions with their enabled flag. A missing, unreadable or
// corrupt configuration reads as disabled (fail closed).
func List(ctx context.Context, s Settings) []Info {
	out := make([]Info, len(builtins))
	for i, b := range builtins {
		out[i] = b
		out[i].Enabled = enabled(ctx, s, b.ID)
	}
	return out
}

func enabled(ctx context.Context, s Settings, id string) bool {
	v, ok, err := s.GetSetting(ctx, SettingKey(id))
	if err != nil || !ok {
		return false
	}
	var c struct {
		Enabled bool `json:"enabled"`
	}
	if json.Unmarshal([]byte(v), &c) != nil {
		return false
	}
	return c.Enabled
}
