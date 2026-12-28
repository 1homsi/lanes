package app_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/1homsi/lanes/internal/app"
	"github.com/1homsi/lanes/internal/domain"
	"github.com/1homsi/lanes/internal/infrastructure/agents"
)

func read(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestIgnoredFilesAreCopiedAside(t *testing.T) {
	w := newWorld(t)
	w.s.Rules.SaveUpTo, w.s.Rules.SaveFor = 1000, 30*24*time.Hour
	p := w.lane("x")
	w.commit(p)
	w.merge(p)
	write(t, p+"/.env", "KEY=2")
	write(t, p+"/gen/deep/run.sh", "echo")
	if err := os.Chmod(p+"/gen/deep/run.sh", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("deep/run.sh", p+"/gen/link"); err != nil {
		t.Fatal(err)
	}
	write(t, p+"/node_modules/x/i.js", strings.Repeat("x", 5000))
	c := w.s.Clean([]domain.Lane{w.want(p, domain.Finished, true)})[0]
	if c.Err != nil || exists(p) {
		t.Fatal(c)
	}
	if read(t, c.Copy+"/.env") != "KEY=2" || read(t, c.Copy+"/gen/link") != "echo" || exists(c.Copy+"/node_modules") {
		t.Fatal("wrong files copied")
	}
	for path, want := range map[string]os.FileMode{
		filepath.Dir(filepath.Dir(c.Copy)): 0o700, c.Copy: 0o700, c.Copy + "/.env": 0o600, c.Copy + "/gen/deep/run.sh": 0o700,
	} {
		if info, err := os.Stat(path); err != nil || info.Mode().Perm() != want {
			t.Errorf("%s: %v, %v", path, info.Mode(), err)
		}
	}

	mine := filepath.Join(filepath.Dir(c.Copy), "mine.txt")
	write(t, mine, "x")
	start := w.s.Now()
	w.s.Now = func() time.Time { return start.Add(29 * 24 * time.Hour) }
	if err := w.s.DropOldCopies(); err != nil || !exists(c.Copy) {
		t.Fatal("dropped too early", err)
	}
	w.s.Now = func() time.Time { return start.Add(31 * 24 * time.Hour) }
	if err := w.s.DropOldCopies(); err != nil || exists(c.Copy) || !exists(mine) {
		t.Fatal("old copy still there, or someone's own file gone", err)
	}
}

func TestLaneStaysWhenCopyingFails(t *testing.T) {
	w := newWorld(t)
	w.s.Rules.SaveUpTo = 1000
	p := w.lane("x")
	w.commit(p)
	w.merge(p)
	write(t, p+"/gen/a", "a")
	write(t, p+"/gen/secret", "b")
	l := w.want(p, domain.Finished, true)
	if err := os.Chmod(p+"/gen/secret", 0); err != nil {
		t.Fatal(err)
	}
	c := w.s.Clean([]domain.Lane{l})[0]
	if c.Err == nil || c.Copy != "" || !exists(p+"/gen/secret") {
		t.Fatalf("%+v", c)
	}
	if left, _ := filepath.Glob(filepath.Join(filepath.Dir(w.dev), "saved", "app", "*")); len(left) != 0 {
		t.Fatalf("half a copy left: %v", left)
	}
}

func TestDone(t *testing.T) {
	w := newWorld(t)
	w.s.Now = time.Now // everything was used just now
	for _, by := range []string{"branch", "folder", "path", "path from elsewhere"} {
		p := w.lane("fix/" + by[:4] + by[len(by)-2:])
		branch := w.git(p, "branch", "--show-current")
		w.commit(p)
		w.merge(p)
		w.want(p, domain.Finished, false)
		repo, name, here := "app", branch, "/"
		switch by {
		case "folder":
			name = filepath.Base(p)
		case "path":
			name = p
		case "path from elsewhere":
			repo, name = "", p
		}
		if _, c, err := w.s.Done(repo, name, here); err != nil || c.Err != nil || exists(p) {
			t.Fatalf("by %s: %v", by, err)
		}
		w.git(w.main, "rev-parse", branch)
	}
	p := w.lane("nothing-made")
	if _, _, err := w.s.Done("", "nothing-made", w.main); err != nil || exists(p) {
		t.Fatal("an empty lane someone names can go too", err)
	}
	if _, _, err := w.s.Done("app", "typo", "/"); err == nil {
		t.Fatal("cleared a lane that doesn't exist")
	}
}

func TestDoneStillChecks(t *testing.T) {
	w := newWorld(t)
	w.s.Now = time.Now
	p := w.lane("x")
	refuse := func(why, here string) {
		t.Helper()
		_, _, err := w.s.Done("app", "x", here)
		if err == nil || !strings.Contains(err.Error(), why) || !exists(p) {
			t.Fatalf("want %q, got %v", why, err)
		}
	}
	w.commit(p)
	refuse("not on any remote", "/")
	w.git(p, "push", "-q", "origin", "x")
	refuse("pushed, not merged", "/")
	write(t, p+"/new.txt", "x")
	refuse("unsaved", "/")
	if err := os.Remove(p + "/new.txt"); err != nil {
		t.Fatal(err)
	}
	refuse("you're inside it", p+"/src")
	w.running = []string{p}
	refuse("program is running", "/")
}

func TestDoneNoticesAMergeNobodyFetched(t *testing.T) {
	w := newWorld(t)
	w.s.Now = time.Now
	p := w.lane("x")
	w.commit(p)
	remote := w.git(w.main, "remote", "get-url", "origin")
	w.git(p, "push", "-q", "origin", "x")
	w.git(remote, "update-ref", "refs/heads/main", "refs/heads/x") // merged on the server
	w.want(p, domain.Pushed, false)
	if _, _, err := w.s.Done("app", "x", "/"); err != nil || exists(p) {
		t.Fatal(err)
	}
}

func TestDoneAsksWhichWhenNamesClash(t *testing.T) {
	w := newWorld(t)
	p := w.lane("x")
	w.git(w.main, "worktree", "add", "-q", "-b", "other", filepath.Join(filepath.Dir(w.dev), "else", "x"))
	if _, _, err := w.s.Done("app", "x", "/"); err == nil || !strings.Contains(err.Error(), p) {
		t.Fatal(err)
	}
}

type failingRemove struct{ app.Worktrees }

func (failingRemove) Remove(domain.Repo, domain.Worktree) error { return errors.New("boom") }

func TestCopyIsReportedEvenIfRemovingFails(t *testing.T) {
	w := newWorld(t)
	w.s.Rules.SaveUpTo = 1000
	p := w.lane("x")
	w.commit(p)
	w.merge(p)
	write(t, p+"/.env", "KEY=2")
	l := w.want(p, domain.Finished, true)
	w.s.Worktrees = failingRemove{w.s.Worktrees}
	if c := w.s.Clean([]domain.Lane{l})[0]; c.Err == nil || read(t, c.Copy+"/.env") != "KEY=2" {
		t.Fatalf("%+v", c)
	}
}

func TestSetup(t *testing.T) {
	home := t.TempDir() // Setenv, so no t.Parallel here
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", "")
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	s := &app.Service{Agents: agents.Files{}}
	run := func(extra ...string) map[string]app.RuleChange {
		t.Helper()
		plan, err := s.PlanSetup(extra)
		if err != nil {
			t.Fatal(err)
		}
		got := map[string]app.RuleChange{}
		for _, c := range plan {
			rel, _ := filepath.Rel(home, c.Path)
			got[rel] = c
			_ = s.Setup(c)
		}
		return got
	}
	if got := run(); len(got) != 0 {
		t.Fatalf("no agents, but %v", got)
	}
	write(t, home+"/.claude/CLAUDE.md", "Be brief.\n")
	write(t, home+"/dotfiles/codex.md", "Mine.\n")
	if err := os.MkdirAll(home+"/.codex", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../dotfiles/codex.md", home+"/.codex/AGENTS.md"); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(home+"/.config/opencode", 0o755); err != nil {
		t.Fatal(err)
	}
	got := run(home + "/.alt.md")
	if len(got) != 3 || exists(home+"/.config/opencode/AGENTS.md") || exists(home+"/.gemini") {
		t.Fatalf("%v", got)
	}
	if text := read(t, home+"/.claude/CLAUDE.md"); !strings.HasPrefix(text, "Be brief.\n") || !strings.Contains(text, "lanes done") {
		t.Fatal(text)
	}
	if text := read(t, home+"/dotfiles/codex.md"); !strings.HasPrefix(text, "Mine.\n") || !strings.Contains(text, "lanes done") {
		t.Fatal("didn't follow the link: ", text)
	}
	for path, c := range run(home + "/.alt.md") {
		if !c.Current {
			t.Errorf("%s changes every time", path)
		}
	}
	write(t, home+"/.codex/AGENTS.override.md", "Override.\n")
	if got := run(); got[".codex/AGENTS.override.md"].Path == "" {
		t.Errorf("Codex reads its override instead: %v", got)
	}
	write(t, home+"/.claude/CLAUDE.md", "<!-- lanes:start -->\nhalf")
	if got := run(); got[".claude/CLAUDE.md"].Err == nil || read(t, home+"/.claude/CLAUDE.md") != "<!-- lanes:start -->\nhalf" {
		t.Error("touched a file with broken markers")
	}
}
