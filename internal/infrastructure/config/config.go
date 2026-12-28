// Package config reads the user's settings.
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Config lives in ~/.config/lanes/config.json. Every field is optional.
type Config struct {
	// Root is where `lanes new` puts worktrees.
	Root string `json:"root"`
	// Scan lists the folders searched for git repositories.
	Scan []string `json:"scan"`
	// Disposable lists ignored paths that are safe to lose, on top of the
	// built-in ones. "gen" matches a folder of that name anywhere; "a/b"
	// matches that path from the top of the worktree.
	Disposable []string `json:"disposable"`
	// QuietHours is how long a finished lane must sit untouched before clean
	// takes it.
	QuietHours float64 `json:"quiet_hours"`
	// EmptyDays is the same, for lanes where nothing was ever committed.
	EmptyDays float64 `json:"empty_days"`
	// BuildDays is how long a build folder must sit unused before
	// `lanes clean --builds` takes it.
	BuildDays float64 `json:"build_days"`
	// SaveMB is how much a finished lane may hold in ignored files that aren't
	// disposable. They're copied aside before it goes. Lanes with more stay,
	// and 0 keeps every lane that has any.
	SaveMB float64 `json:"save_mb"`
	// SaveDays is how long those copies are kept.
	SaveDays float64 `json:"save_days"`
	// Copies is where they go. It isn't a setting.
	Copies string `json:"-"`
}

// Load reads the config file, falling back to defaults for anything missing.
func Load() (Config, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return Config{}, err
	}
	c := Config{
		Root:       filepath.Join(home, "lanes"),
		Scan:       []string{filepath.Join(home, "dev")},
		QuietHours: 2,
		EmptyDays:  3,
		BuildDays:  3,
		SaveMB:     100,
		SaveDays:   30,
		Copies:     filepath.Join(home, ".local", "state", "lanes", "saved"),
	}
	file := os.Getenv("LANES_CONFIG")
	if file == "" {
		file = filepath.Join(home, ".config", "lanes", "config.json")
	}
	data, err := os.ReadFile(file)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return c, err
	}
	if err == nil {
		if err := json.Unmarshal(data, &c); err != nil {
			return c, fmt.Errorf("%s: %w", file, err)
		}
	}
	c.Root = expand(c.Root, home)
	for i := range c.Scan {
		c.Scan[i] = expand(c.Scan[i], home)
	}
	if !filepath.IsAbs(c.Root) {
		return c, fmt.Errorf("%s: root must be an absolute path", file)
	}
	return c, nil
}

func expand(p, home string) string {
	if p == "~" {
		return home
	}
	if rest, ok := strings.CutPrefix(p, "~/"); ok {
		return filepath.Join(home, rest)
	}
	return p
}
