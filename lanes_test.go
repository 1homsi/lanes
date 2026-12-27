package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// world is a throwaway remote plus a clone, using real git.
type world struct {
	t    *testing.T
	main string
	c    Config
	in   *Inspector
}

func newWorld(t *testing.T) *world {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range map[string]string{
		"HOME": dir, "GIT_CONFIG_GLOBAL": filepath.Join(dir, "gitconfig"), "GIT_CONFIG_SYSTEM": os.DevNull,
	} {
		t.Setenv(k, v)
	}
	write(t, filepath.Join(dir, "gitconfig"), "[user]\nname=t\nemail=t@example.com\n[init]\ndefaultBranch=main\n[protocol \"file\"]\nallow=always\n")
	w := &world{t: t, main: filepath.Join(dir, "dev", "app")}
	w.c = Config{Root: filepath.Join(dir, "lanes"), Scan: []string{filepath.Join(dir, "dev")}, QuietHours: 2, EmptyDays: 3}
	w.in = &Inspector{
		Config: w.c,
		Now:    time.Now().Add(30 * 24 * time.Hour), // so nothing counts as recent
		Busy:   []string{"/"},
		PRs:    func(string, string) ([]PR, error) { return nil, nil },
	}
	remote := filepath.Join(dir, "remote.git")
	w.git(dir, "init", "-q", "--bare", remote)
	w.git(dir, "init", "-q", w.main)
	write(t, filepath.Join(w.main, "a.txt"), "one\n")
	write(t, filepath.Join(w.main, ".gitignore"), "node_modules/\n.env\nnotes/\ngen/\n")
	w.git(w.main, "add", ".")
	w.git(w.main, "commit", "-qm", "first")
	w.git(w.main, "remote", "add", "origin", remote)
	w.git(w.main, "push", "-q", "-u", "origin", "main")
	w.git(w.main, "remote", "set-head", "origin", "main")
	return w
}

func (w *world) git(dir string, args ...string) string {
	w.t.Helper()
	out, err := git(dir, args...)
	if err != nil {
		w.t.Fatalf("git %v: %v", args, err)
	}
	return strings.TrimSpace(out)
}

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func (w *world) lane(name string) string {
	w.t.Helper()
	r, err := readRepo(w.main)
	if err != nil {
		w.t.Fatal(err)
	}
	path, _, err := newLane(w.c, r, name, "")
	if err != nil {
		w.t.Fatal(err)
	}
	return path
}

func (w *world) commit(path string) string {
	w.t.Helper()
	write(w.t, filepath.Join(path, "work.txt"), path+time.Now().String())
	w.git(path, "add", "work.txt")
	w.git(path, "commit", "-qm", "work")
	return w.git(path, "rev-parse", "HEAD")
}

// merge lands the lane on the remote's main with a normal merge.
func (w *world) merge(path string) {
	w.t.Helper()
	w.git(path, "push", "-q", "origin", "HEAD:main")
	w.git(w.main, "fetch", "-q")
}

func (w *world) inspect(path string) Lane {
	w.t.Helper()
	r, err := readRepo(w.main)
	if err != nil {
		w.t.Fatal(err)
	}
	for _, x := range r.Worktrees {
		if x.Path == path {
			return w.in.Inspect(r, x)
		}
	}
	w.t.Fatalf("git doesn't list %s", path)
	return Lane{}
}

func (w *world) want(path string, s State, removable bool) Lane {
	w.t.Helper()
	l := w.inspect(path)
	if l.State != s || l.Removable != removable {
		w.t.Fatalf("got %s removable=%v (%s), want %s removable=%v", l.State, l.Removable, l.Note, s, removable)
	}
	return l
}

func TestFinishedLaneIsRemovedAndBranchKept(t *testing.T) {
	w := newWorld(t)
	p := w.lane("fix/tax")
	if want := filepath.Join(w.c.Root, "app", "fix-tax"); p != want {
		t.Fatalf("lane at %s, want %s", p, want)
	}
	head := w.commit(p)
	w.merge(p)
	write(t, filepath.Join(p, "node_modules", "x", "i.js"), "x")
	l := w.want(p, Finished, true)
	if err := w.in.remove(l); err != nil {
		t.Fatal(err)
	}
	if exists(p) || exists(filepath.Dir(p)) {
		t.Fatal("folder still there")
	}
	if got := w.git(w.main, "rev-parse", "fix/tax"); got != head {
		t.Fatal("branch lost")
	}
}

func TestKeepsAnythingUnsaved(t *testing.T) {
	cases := map[string]struct {
		spoil func(w *world, p string)
		state State
	}{
		"edited file":    {func(w *world, p string) { write(w.t, p+"/a.txt", "edited") }, Dirty},
		"untracked file": {func(w *world, p string) { write(w.t, p+"/new.txt", "x") }, Dirty},
		"staged file": {func(w *world, p string) {
			write(w.t, p+"/s.txt", "x")
			w.git(p, "add", "s.txt")
		}, Dirty},
		"staged rename": {func(w *world, p string) { w.git(p, "mv", "a.txt", "b.txt") }, Dirty},
		"untracked hidden by config": {func(w *world, p string) {
			w.git(p, "config", "status.showUntrackedFiles", "no")
			write(w.t, p+"/new.txt", "x")
		}, Dirty},
		"assume-unchanged edit": {func(w *world, p string) {
			w.git(p, "update-index", "--assume-unchanged", "a.txt")
			write(w.t, p+"/a.txt", "secret edit")
		}, Unsure},
		"skip-worktree edit": {func(w *world, p string) {
			w.git(p, "update-index", "--skip-worktree", "a.txt")
			write(w.t, p+"/a.txt", "secret edit")
		}, Unsure},
		"ignored env file": {func(w *world, p string) { write(w.t, p+"/.env", "KEY=1") }, Leftover},
		"ignored notes":    {func(w *world, p string) { write(w.t, p+"/notes/todo.md", "x") }, Leftover},
		"unpushed commit":  {func(w *world, p string) { w.commit(p) }, Unpushed},
		"half-done rebase": {func(w *world, p string) {
			write(w.t, w.git(p, "rev-parse", "--absolute-git-dir")+"/rebase-merge/x", "")
		}, Dirty},
		"locked":             {func(w *world, p string) { w.git(p, "worktree", "lock", p) }, InUse},
		"program inside":     {func(w *world, p string) { w.in.Busy = []string{p + "/src"} }, InUse},
		"processes unknown":  {func(w *world, p string) { w.in.Busy = nil }, Unsure},
		"worktree inside it": {func(w *world, p string) { w.git(p, "worktree", "add", "-q", "-b", "inner", p+"/node_modules/inner") }, InUse},
		"broken index": {func(w *world, p string) {
			write(w.t, w.git(p, "rev-parse", "--absolute-git-dir")+"/index", "garbage")
		}, Unsure},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			p := w.lane("x")
			w.commit(p)
			w.merge(p)
			before := w.want(p, Finished, true)
			c.spoil(w, p)
			w.want(p, c.state, false)
			// Even with an out-of-date verdict in hand, remove must refuse.
			if err := w.in.remove(before); err == nil {
				t.Fatal("remove went ahead")
			}
			if !exists(p) {
				t.Fatal("folder deleted")
			}
		})
	}
}

func TestIgnoredFilesThatAreSafe(t *testing.T) {
	w := newWorld(t)
	p := w.lane("x")
	w.commit(p)
	w.merge(p)
	write(t, w.main+"/.env", "KEY=1")
	write(t, p+"/.env", "KEY=1") // same as the main copy
	write(t, p+"/gen/out.go", "x")
	w.want(p, Leftover, false)
	w.in.Config.Disposable = []string{"gen"}
	w.want(p, Finished, true)
	write(t, p+"/.env", "KEY=2")
	w.want(p, Leftover, false)
}

func TestDisposablePathMatchesFromTheTop(t *testing.T) {
	in := &Inspector{Config: Config{Disposable: []string{"api/gen", ""}}}
	for p, want := range map[string]bool{
		"api/gen/": true, "api/gen/x.go": true, "web/api/gen/": false, "api/general/": false,
		"a/node_modules/": true, "my_node_modules/": false, "x.log": true, ".env": false,
	} {
		if got := in.isDisposable(p); got != want {
			t.Errorf("%s: got %v", p, got)
		}
	}
}

func TestNewLaneIsNotMistakenForMerged(t *testing.T) {
	w := newWorld(t)
	p := w.lane("x")
	w.in.Now = time.Now()
	w.want(p, Empty, false)
	w.in.Now = time.Now().Add(4 * 24 * time.Hour)
	w.want(p, Empty, true)
}

func TestRecentlyUsedLaneIsLeftAlone(t *testing.T) {
	w := newWorld(t)
	p := w.lane("x")
	w.commit(p)
	w.merge(p)
	w.in.Now = time.Now().Add(time.Hour)
	w.want(p, Finished, false)
	w.in.Now = time.Now().Add(3 * time.Hour)
	w.want(p, Finished, true)
}

func TestPullRequests(t *testing.T) {
	w := newWorld(t)
	p := w.lane("x")
	head := w.commit(p)
	w.git(p, "push", "-q", "origin", "x")
	prs := func(list []PR, err error) {
		w.in.PRs = func(string, string) ([]PR, error) { return list, err }
	}
	prs(nil, nil)
	w.want(p, Pushed, false)
	prs(nil, errors.New("offline"))
	w.want(p, Pushed, false)
	prs([]PR{{1, "OPEN", head}}, nil)
	w.want(p, Review, false)
	prs([]PR{{1, "CLOSED", head}}, nil)
	w.want(p, Pushed, false)
	prs([]PR{{1, "MERGED", head}}, nil)
	w.want(p, Finished, true)
	prs([]PR{{2, "OPEN", head}, {1, "MERGED", head}}, nil)
	w.want(p, Review, false)

	// Another commit after the squash merge has not been merged.
	prs([]PR{{1, "MERGED", head}}, nil)
	next := w.commit(p)
	w.want(p, Unpushed, false)
	// The PR moved past this copy, which is therefore fully included.
	w.git(p, "reset", "-q", "--hard", head)
	prs([]PR{{1, "MERGED", next}}, nil)
	w.want(p, Finished, true)
	prs([]PR{{1, "MERGED", strings.Repeat("1", 40)}}, nil)
	w.want(p, Pushed, false)
}

func TestDetachedCommitsAreKept(t *testing.T) {
	w := newWorld(t)
	p := filepath.Join(w.c.Root, "app", "d")
	w.git(w.main, "worktree", "add", "-q", "--detach", p)
	w.commit(p)
	w.want(p, Unpushed, false)
	// Stepping back to main hides the commit from HEAD, but it still exists.
	w.git(p, "checkout", "-q", "origin/main")
	w.want(p, Unpushed, false)
}

func TestMissingFolder(t *testing.T) {
	w := newWorld(t)
	p := w.lane("x")
	head := w.commit(p)
	if err := os.RemoveAll(p); err != nil {
		t.Fatal(err)
	}
	if err := w.in.remove(w.want(p, Gone, true)); err != nil {
		t.Fatal(err)
	}
	if w.git(w.main, "rev-parse", "x") != head {
		t.Fatal("branch lost")
	}

	d := filepath.Join(w.c.Root, "app", "d")
	w.git(w.main, "worktree", "add", "-q", "--detach", d)
	w.commit(d)
	if err := os.RemoveAll(d); err != nil {
		t.Fatal(err)
	}
	w.want(d, Gone, false)
}

func TestSubmodulesAreLeftToAPerson(t *testing.T) {
	w := newWorld(t)
	sub := filepath.Join(filepath.Dir(w.main), "sub")
	w.git(filepath.Dir(w.main), "init", "-q", sub)
	w.commit(sub)
	p := w.lane("x")
	w.git(p, "submodule", "add", "-q", sub, "lib")
	w.git(p, "commit", "-qm", "add submodule")
	w.merge(p)
	w.want(p, Unsure, false)
}

func TestFindsStraysAndOrphans(t *testing.T) {
	w := newWorld(t)
	stray := filepath.Join(filepath.Dir(filepath.Dir(w.main)), "elsewhere")
	w.git(w.main, "worktree", "add", "-q", "-b", "stray", stray)
	orphan := filepath.Join(w.main, ".claude", "worktrees", "old")
	write(t, orphan+"/.git", "gitdir: /nowhere/.git/worktrees/old\n")
	repos, orphans := findRepos(w.c)
	if len(repos) != 1 || len(repos[0].Worktrees) != 1 || repos[0].Worktrees[0].Path != stray {
		t.Fatalf("repos: %+v", repos)
	}
	if len(orphans) != 1 || orphans[0] != orphan {
		t.Fatalf("orphans: %v", orphans)
	}
}

func TestNewReusesBranchAndRefusesToOverwrite(t *testing.T) {
	w := newWorld(t)
	w.git(w.main, "branch", "old")
	if b := w.git(w.lane("old"), "branch", "--show-current"); b != "old" {
		t.Fatal(b)
	}
	r, _ := readRepo(w.main)
	for _, bad := range []string{"old", "../../escape", "-x", ""} {
		if _, _, err := newLane(w.c, r, bad, ""); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestInspectDoesNotCountAsUse(t *testing.T) {
	w := newWorld(t)
	p := w.lane("x")
	gitDir := w.git(p, "rev-parse", "--absolute-git-dir")
	old := time.Now().Add(-100 * time.Hour)
	for _, f := range []string{"HEAD", "index", "logs/HEAD", "../../../.git/HEAD"} {
		_ = os.Chtimes(filepath.Join(gitDir, f), old, old)
	}
	w.inspect(p)
	if time.Since(lastUsed(gitDir)) < 99*time.Hour {
		t.Fatal("inspecting made the lane look used")
	}
}

func TestLooksInsideAScanFolderThatIsARepo(t *testing.T) {
	w := newWorld(t)
	w.git(w.main, "worktree", "add", "-q", "-b", "stray", filepath.Join(filepath.Dir(w.main), "stray"))
	w.git(w.c.Scan[0], "init", "-q")
	repos, _ := findRepos(w.c)
	for _, r := range repos {
		if r.Main == w.main && len(r.Worktrees) == 1 {
			return
		}
	}
	t.Fatalf("missed the inner repo: %+v", repos)
}

func TestNearbyShowsOnlyTheCurrentFolder(t *testing.T) {
	w := newWorld(t)
	dev := w.c.Scan[0]
	other := filepath.Join(dev, "group", "other")
	w.git(dev, "init", "-q", other)
	w.commit(other)
	lane := w.lane("x")
	write(t, filepath.Join(w.main, "sub", "f"), "x")
	repos, _ := findRepos(w.c)
	outside := filepath.Join(filepath.Dir(dev), "outside")
	w.git(dev, "init", "-q", outside)
	w.commit(outside)
	for here, want := range map[string]string{
		w.main:                       "app",
		filepath.Join(w.main, "sub"): "app",
		lane:                         "app",
		filepath.Dir(other):          "other",
		dev:                          "app other",
		outside:                      "outside",
		w.c.Root:                     "",
	} {
		near, _ := nearby(repos, nil, here)
		var names []string
		for _, r := range near {
			names = append(names, r.Name)
		}
		if got := strings.Join(names, " "); got != want {
			t.Errorf("in %s: got %q, want %q", here, got, want)
		}
	}
}
