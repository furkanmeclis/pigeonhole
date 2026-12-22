// Package alerts is keyword alerts, a core feature. The owner defines words or phrases; a
// message of an allowed chat that contains one is marked with an alert on the copy delivered
// to agents, audited (keyword ids only) and, if the owner wants, announced by a notification
// that shows the chat name and the keyword, never the message.
//
// It only sees what the ingest pipeline already let through the gate and stored: messages of
// chats in an active project, and transcripts of those messages.
package alerts

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"
)

// Match modes.
const (
	ModeWord     = "word"     // whole words only (default)
	ModeContains = "contains" // anywhere, also inside longer words
)

// Limits.
const (
	MaxWords   = 100
	MaxWordLen = 100 // runes
	maxIDLen   = 40
)

// SettingKey is where the configuration is stored (JSON).
const SettingKey = "alerts_keywords"

// Settings is the key/value store the configuration lives in (*store.DB).
type Settings interface {
	GetSetting(ctx context.Context, key string) (string, bool, error)
	SetSetting(ctx context.Context, key, value string) error
}

// Word is one keyword or phrase.
type Word struct {
	ID       string   `json:"id"`       // kw_…, assigned by the server
	Text     string   `json:"text"`     // as the owner typed it; matched case- and diacritic-insensitively
	Mode     string   `json:"mode"`     // word | contains
	Projects []string `json:"projects"` // empty = every project
}

// Config is the keyword alerts configuration.
type Config struct {
	Enabled bool   `json:"enabled"` // default false
	Notify  bool   `json:"notify"`  // macOS notification on a match; default true
	Words   []Word `json:"words"`
}

// Default is the configuration of a fresh install: off, notifications on, no words.
func Default() Config { return Config{Notify: true, Words: []Word{}} }

// Load reads the stored configuration. Missing, unreadable, corrupt or invalid reads as
// Default() (off): alerts add information, so failing means no alerts.
func Load(ctx context.Context, s Settings) Config {
	v, ok, err := s.GetSetting(ctx, SettingKey)
	if err != nil || !ok {
		return Default()
	}
	c := Default()
	if json.Unmarshal([]byte(v), &c) != nil || c.Validate() != nil {
		return Default()
	}
	c.normalize()
	return c
}

// Save validates c and stores it.
func Save(ctx context.Context, s Settings, c Config) error {
	if err := c.Validate(); err != nil {
		return err
	}
	c.normalize()
	b, err := json.Marshal(c)
	if err != nil {
		return err
	}
	return s.SetSetting(ctx, SettingKey, string(b))
}

func (c *Config) normalize() {
	if c.Words == nil {
		c.Words = []Word{}
	}
	for i := range c.Words {
		if c.Words[i].Projects == nil {
			c.Words[i].Projects = []string{}
		}
	}
}

// AssignIDs gives new words (empty id) an id, the default mode and an empty project list.
func (c *Config) AssignIDs() {
	for i := range c.Words {
		w := &c.Words[i]
		if w.ID == "" {
			b := make([]byte, 6)
			_, _ = rand.Read(b)
			w.ID = "kw_" + hex.EncodeToString(b)
		}
		if w.Mode == "" {
			w.Mode = ModeWord
		}
		w.Text = strings.TrimSpace(w.Text)
	}
	c.normalize()
}

func validID(id string) bool {
	if !strings.HasPrefix(id, "kw_") || len(id) <= 3 || len(id) > maxIDLen {
		return false
	}
	for _, r := range id[3:] {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '_') {
			return false
		}
	}
	return true
}

// Validate returns the first problem as "field: reason".
func (c Config) Validate() error {
	if len(c.Words) > MaxWords {
		return fmt.Errorf("words: at most %d", MaxWords)
	}
	ids, folded := map[string]bool{}, map[string]bool{}
	for _, w := range c.Words {
		if !validID(w.ID) {
			return errors.New("words: invalid id")
		}
		if ids[w.ID] {
			return fmt.Errorf("words: duplicate id %q", w.ID)
		}
		ids[w.ID] = true
		t := strings.TrimSpace(w.Text)
		if t == "" || Fold(t) == "" {
			return errors.New("words: text is empty")
		}
		if utf8.RuneCountInString(t) > MaxWordLen {
			return errors.New("words: text is too long")
		}
		if w.Mode != ModeWord && w.Mode != ModeContains {
			return fmt.Errorf("words: unknown mode %q", w.Mode)
		}
		k := w.Mode + "\x00" + Fold(t)
		if folded[k] {
			return fmt.Errorf("words: duplicate word %q", Fold(t))
		}
		folded[k] = true
		for _, p := range w.Projects {
			if p == "" || len(p) > 128 {
				return errors.New("words: invalid project id")
			}
		}
	}
	return nil
}
