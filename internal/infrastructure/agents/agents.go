// Package agents knows where coding agents keep the instructions they read in
// every chat.
package agents

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/1homsi/lanes/internal/app"
)

// Files implements app.Agents.
type Files struct{}

// Installed counts an agent as installed if its settings folder exists.
func (Files) Installed() ([]app.AgentFile, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	var found []app.AgentFile
	add := func(agent, dir, file string) {
		if info, err := os.Stat(dir); err == nil && info.IsDir() {
			found = append(found, app.AgentFile{Agent: agent, Path: filepath.Join(dir, file)})
		}
	}
	claude := filepath.Join(home, ".claude")
	add("Claude Code", claude, "CLAUDE.md")
	if dir := os.Getenv("CLAUDE_CONFIG_DIR"); filepath.IsAbs(dir) {
		add("Claude Code", filepath.Clean(dir), "CLAUDE.md")
	}

	codex := filepath.Join(home, ".codex")
	if dir := os.Getenv("CODEX_HOME"); filepath.IsAbs(dir) {
		codex = filepath.Clean(dir)
	}
	// Codex reads only the override when there is one.
	if hasText(filepath.Join(codex, "AGENTS.override.md")) {
		add("Codex", codex, "AGENTS.override.md")
	} else {
		add("Codex", codex, "AGENTS.md")
	}

	// OpenCode falls back to Claude's file, and starting one of its own would
	// hide whatever else that says.
	opencode := filepath.Join(home, ".config", "opencode")
	if exists(filepath.Join(opencode, "AGENTS.md")) || !exists(claude) {
		add("OpenCode", opencode, "AGENTS.md")
	} else if exists(opencode) {
		found = append(found, app.AgentFile{Agent: "OpenCode", Path: filepath.Join(claude, "CLAUDE.md")})
	}
	add("Gemini", filepath.Join(home, ".gemini"), "GEMINI.md")
	return found, nil
}

func (Files) Read(path string) (string, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	return string(data), err
}

// Write goes through links, since many people link these files to a dotfiles
// repo.
func (Files) Write(path, text string) error {
	if real, err := filepath.EvalSymlinks(path); err == nil {
		path = real
	}
	mode := fs.FileMode(0o644)
	if info, err := os.Stat(path); err == nil {
		mode = info.Mode().Perm()
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".lanes-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.WriteString(text)
	if err := errors.Join(err, tmp.Chmod(mode), tmp.Close()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func hasText(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Size() > 0
}
