// Package privacy is sensitive-data masking, a core privacy setting. It masks IBANs, Turkish national
// ids, card numbers and (optionally) phone numbers and e-mail addresses in what agents read.
// Stored messages are never changed: masking happens on the copy handed to an agent.
package privacy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
)

// Categories.
const (
	CatIBAN  = "iban"
	CatTCKN  = "tckn"
	CatCard  = "card"
	CatPhone = "phone"
	CatEmail = "email"
)

// AllCategories lists every category in display order.
var AllCategories = []string{CatIBAN, CatTCKN, CatCard, CatPhone, CatEmail}

// SettingKey is where the masking configuration is stored (JSON).
const SettingKey = "privacy_masking"

// legacyKey is where development builds stored it; read when SettingKey is missing.
const legacyKey = "ext_redact"

// Settings is the key/value store the configuration lives in (*store.DB).
type Settings interface {
	GetSetting(ctx context.Context, key string) (string, bool, error)
	SetSetting(ctx context.Context, key, value string) error
}

// Note is what hello tells an agent when masking applies to one of its projects.
const Note = "Some values in message text are masked as [IBAN], [TCKN], [CARD], [PHONE] or [EMAIL]; the originals are not available to agents."

// Config is the masking configuration.
type Config struct {
	Enabled    bool     `json:"enabled"`    // default false
	Projects   []string `json:"projects"`   // empty = all projects
	Categories []string `json:"categories"` // default iban, tckn, card
}

// Default is the configuration of a fresh install: off.
func Default() Config {
	return Config{Categories: []string{CatIBAN, CatTCKN, CatCard}}
}

// maskAll is used when the stored configuration cannot be read: every category, every
// project. A masking setting that cannot be read must not leak what it may have hidden.
func maskAll() Config {
	return Config{Enabled: true, Categories: append([]string(nil), AllCategories...)}
}

// Load reads the stored configuration. Missing means Default() (off); an unreadable, corrupt
// or invalid configuration masks everything (fail closed).
func Load(ctx context.Context, s Settings) Config {
	v, ok, err := s.GetSetting(ctx, SettingKey)
	if err == nil && !ok {
		v, ok, err = s.GetSetting(ctx, legacyKey)
	}
	if err != nil {
		return maskAll()
	}
	if !ok {
		return Default()
	}
	c := Default()
	if json.Unmarshal([]byte(v), &c) != nil || c.Validate() != nil {
		return maskAll()
	}
	return c
}

// Save validates c and stores it.
func Save(ctx context.Context, s Settings, c Config) error {
	if err := c.Validate(); err != nil {
		return err
	}
	if c.Categories == nil {
		c.Categories = []string{}
	}
	b, err := json.Marshal(c)
	if err != nil {
		return err
	}
	return s.SetSetting(ctx, SettingKey, string(b))
}

// Validate returns the first problem as "field: reason".
func (c Config) Validate() error {
	for _, p := range c.Projects {
		if p == "" || len(p) > 128 {
			return errors.New("projects: invalid project id")
		}
	}
	seen := map[string]bool{}
	for _, k := range c.Categories {
		known := false
		for _, a := range AllCategories {
			known = known || a == k
		}
		if !known {
			return fmt.Errorf("categories: unknown category %q", k)
		}
		if seen[k] {
			return fmt.Errorf("categories: duplicate %q", k)
		}
		seen[k] = true
	}
	return nil
}

// Applies reports whether masking is on for a chat in projectIDs: enabled, and either all
// projects are selected or at least one of projectIDs is.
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

func (c Config) has(cat string) bool {
	for _, k := range c.Categories {
		if k == cat {
			return true
		}
	}
	return false
}
