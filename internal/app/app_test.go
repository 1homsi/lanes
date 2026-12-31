// Package app_test drives the application against real, throwaway git repos.
package app_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/1homsi/lanes/internal/app"
	"github.com/1homsi/lanes/internal/domain"
	"github.com/1homsi/lanes/internal/infrastructure/agents"
	"github.com/1homsi/lanes/internal/infrastructure/cargo"
	"github.com/1homsi/lanes/internal/infrastructure/copies"
	"github.com/1homsi/lanes/internal/infrastructure/git"
	"github.com/1homsi/lanes/internal/infrastructure/github"
	"github.com/1homsi/lanes/internal/infrastructure/system"
)

func TestMain(m *testing.M) {
	// Keep the developer's own git settings out of it.
	dir, err := os.MkdirTemp("", "lanes")
	if err != nil {
		panic(err)
	}
	conf := filepath.Join(dir, "gitconfig")
	text := "[user]\nname=t\nemail=t@example.com\n[init]\ndefaultBranch=main\n[protocol \"file\"]\nallow=always\n"
	if err := os.WriteFile(conf, []byte(text), 0o600); err != nil {
		panic(err)
	}
	os.Setenv("HOME", dir)
	os.Setenv("GIT_CONFIG_GLOBAL", conf)
	os.Setenv("GIT_CONFIG_SYSTEM", os.DevNull)
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

// world is a throwaway remote plus a clone. It doubles as the machine, so tests
// decide which programs are running.
type world struct {
	t       *testing.T
	dev     string
	main    string
	s       *app.Service
	running []string
	prs     []domain.PullRequest
	prErr   error
}

func (w *world) Running() []string        { return w.running }
func (w *world) DiskUseKB(string) int64   { return 1 }
func (w *world) RemoveIfEmpty(dir string) { system.Machine{}.RemoveIfEmpty(dir) }

func newWorld(t *testing.T) *world {
	t.Helper()
	t.Parallel()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	w := &world{t: t, dev: filepath.Join(dir, "dev"), running: []string{"/"}}
	w.main = filepath.Join(w.dev, "app")
	root := filepath.Join(dir, "lanes")
	w.s = &app.Service{
		Repos: git.Repos{Scan: []string{root, w.dev}},
		Worktrees: git.Worktrees{PullRequests: func(ask []github.Branch) map[github.Branch]github.Answer {
			answers := map[github.Branch]github.Answer{}
			for _, b := range ask {
				answers[b] = github.Answer{PullRequests: w.prs, Err: w.prErr}
			}
			return answers
		}},
		BuildFolders: cargo.Builds{},
		Machine:      w,
		Copies:       copies.Folder(filepath.Join(dir, "saved")),
		Agents:       agents.Files{},
		Rules:        domain.Rules{Quiet: 2 * time.Hour, EmptyAfter: 72 * time.Hour, BuildAfter: 72 * time.Hour},
		Root:         root,
		Now:          func() time.Time { return time.Now().Add(30 * 24 * time.Hour) }, // nothing counts as recent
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
	out, err := system.Run(time.Minute, dir, "git", args...)
	if err != nil {
		w.t.Fatalf("git %v: %v", args, err)
	}
	return strings.TrimSpace(out)
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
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
	made, err := w.s.Create("app", name, "", "/", false)
	if err != nil {
		w.t.Fatal(err)
	}
	return made.Path
}

func (w *world) want(path string, s domain.State, removable bool) domain.Lane {
	w.t.Helper()
	lanes, _, err := w.s.List(app.Scope{Repo: "app"})
	if err != nil {
		w.t.Fatal(err)
	}
	for _, l := range lanes {
		if l.Worktree.Path != path {
			continue
		}
		if l.State != s || l.Removable != removable {
			w.t.Fatalf("got %s removable=%v (%s), want %s removable=%v", l.State, l.Removable, l.Note, s, removable)
		}
		return l
	}
	w.t.Fatalf("%s isn't listed", path)
	return domain.Lane{}
}

func (w *world) remove(l domain.Lane) error { return w.s.Clean([]domain.Lane{l})[0].Err }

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

func TestFinishedLaneIsRemovedAndBranchKept(t *testing.T) {
	w := newWorld(t)
	p := w.lane("fix/tax")
	if want := filepath.Join(w.s.Root, "app", "fix-tax"); p != want {
		t.Fatalf("lane at %s, want %s", p, want)
	}
	head := w.commit(p)
	w.merge(p)
	write(t, filepath.Join(p, "node_modules", "x", "i.js"), "x")
	l := w.want(p, domain.Finished, true)
	if err := w.remove(l); err != nil {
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
		state domain.State
	}{
		"edited file":    {func(w *world, p string) { write(w.t, p+"/a.txt", "edited") }, domain.Dirty},
		"untracked file": {func(w *world, p string) { write(w.t, p+"/new.txt", "x") }, domain.Dirty},
		"staged file": {func(w *world, p string) {
			write(w.t, p+"/s.txt", "x")
			w.git(p, "add", "s.txt")
		}, domain.Dirty},
		"staged rename": {func(w *world, p string) { w.git(p, "mv", "a.txt", "b.txt") }, domain.Dirty},
		"untracked hidden by config": {func(w *world, p string) {
			w.git(p, "config", "status.showUntrackedFiles", "no")
			write(w.t, p+"/new.txt", "x")
		}, domain.Dirty},
		"assume-unchanged edit": {func(w *world, p string) {
			w.git(p, "update-index", "--assume-unchanged", "a.txt")
			write(w.t, p+"/a.txt", "secret edit")
		}, domain.Unsure},
		"skip-worktree edit": {func(w *world, p string) {
			w.git(p, "update-index", "--skip-worktree", "a.txt")
			write(w.t, p+"/a.txt", "secret edit")
		}, domain.Unsure},
		"ignored env file": {func(w *world, p string) { write(w.t, p+"/.env", "KEY=1") }, domain.Leftover},
		"ignored notes":    {func(w *world, p string) { write(w.t, p+"/notes/todo.md", "x") }, domain.Leftover},
		"unpushed commit":  {func(w *world, p string) { w.commit(p) }, domain.Unpushed},
		"half-done rebase": {func(w *world, p string) {
			write(w.t, w.git(p, "rev-parse", "--absolute-git-dir")+"/rebase-merge/x", "")
		}, domain.Dirty},
		"locked":             {func(w *world, p string) { w.git(p, "worktree", "lock", p) }, domain.InUse},
		"program inside":     {func(w *world, p string) { w.running = []string{p + "/src"} }, domain.InUse},
		"processes unknown":  {func(w *world, p string) { w.running = nil }, domain.Unsure},
		"worktree inside it": {func(w *world, p string) { w.git(p, "worktree", "add", "-q", "-b", "inner", p+"/node_modules/inner") }, domain.InUse},
		"broken index": {func(w *world, p string) {
			write(w.t, w.git(p, "rev-parse", "--absolute-git-dir")+"/index", "garbage")
		}, domain.Unsure},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			p := w.lane("x")
			w.commit(p)
			w.merge(p)
			before := w.want(p, domain.Finished, true)
			c.spoil(w, p)
			w.want(p, c.state, false)
			// Even with an out-of-date verdict in hand, remove must refuse.
			if err := w.remove(before); err == nil {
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
	w.want(p, domain.Leftover, false)
	w.s.Rules.Disposable = []string{"gen"}
	w.want(p, domain.Finished, true)
	write(t, p+"/.env", "KEY=2")
	w.want(p, domain.Leftover, false)
}

func TestDetachedCommitsAreKept(t *testing.T) {
	w := newWorld(t)
	p := filepath.Join(w.s.Root, "app", "d")
	w.git(w.main, "worktree", "add", "-q", "--detach", p)
	w.commit(p)
	w.want(p, domain.Unpushed, false)
	// Stepping back to main hides the commit from HEAD, but it still exists.
	w.git(p, "checkout", "-q", "origin/main")
	w.want(p, domain.Unpushed, false)
}

func TestMissingFolder(t *testing.T) {
	w := newWorld(t)
	p := w.lane("x")
	head := w.commit(p)
	if err := os.RemoveAll(p); err != nil {
		t.Fatal(err)
	}
	if err := w.remove(w.want(p, domain.Gone, true)); err != nil {
		t.Fatal(err)
	}
	if w.git(w.main, "rev-parse", "x") != head {
		t.Fatal("branch lost")
	}

	d := filepath.Join(w.s.Root, "app", "d")
	w.git(w.main, "worktree", "add", "-q", "--detach", d)
	w.commit(d)
	if err := os.RemoveAll(d); err != nil {
		t.Fatal(err)
	}
	w.want(d, domain.Gone, false)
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
	w.want(p, domain.Unsure, false)
}

func TestRecentUse(t *testing.T) {
	w := newWorld(t)
	p := w.lane("x")
	in := func(d time.Duration) { w.s.Now = func() time.Time { return time.Now().Add(d) } }
	in(0)
	w.want(p, domain.Empty, false)
	in(4 * 24 * time.Hour)
	w.want(p, domain.Empty, true)
	w.commit(p)
	w.merge(p)
	in(time.Hour)
	w.want(p, domain.Finished, false)
	in(3 * time.Hour)
	w.want(p, domain.Finished, true)
}

func TestPullRequests(t *testing.T) {
	w := newWorld(t)
	p := w.lane("x")
	head := w.commit(p)
	w.git(p, "push", "-q", "origin", "x")
	pr := func(state domain.PullRequestState, commit string) {
		w.prs = []domain.PullRequest{{Number: 1, State: state, Head: commit}}
	}
	w.want(p, domain.Pushed, false)
	w.prErr = errors.New("offline")
	w.want(p, domain.Pushed, false)
	w.prErr = nil
	pr(domain.Open, head)
	w.want(p, domain.Review, false)
	pr(domain.Merged, head)
	w.want(p, domain.Finished, true)

	// Another commit after the squash merge has not been merged.
	next := w.commit(p)
	w.want(p, domain.Unpushed, false)
	// The PR moved past this copy, which is therefore fully included.
	w.git(p, "reset", "-q", "--hard", head)
	pr(domain.Merged, next)
	w.want(p, domain.Finished, true)
	pr(domain.Merged, strings.Repeat("1", 40)) // a commit we don't have
	w.want(p, domain.Pushed, false)
}

func TestLookingDoesNotCountAsUse(t *testing.T) {
	w := newWorld(t)
	p := w.lane("x")
	gitDir := w.git(p, "rev-parse", "--absolute-git-dir")
	old := time.Now().Add(-100 * time.Hour)
	for _, f := range []string{"HEAD", "index", "logs/HEAD"} {
		if err := os.Chtimes(filepath.Join(gitDir, f), old, old); err != nil {
			t.Fatal(err)
		}
	}
	w.s.Now = time.Now
	w.want(p, domain.Empty, true)
	w.want(p, domain.Empty, true)
}

func TestFindsStraysAndOrphans(t *testing.T) {
	w := newWorld(t)
	stray := filepath.Join(filepath.Dir(w.dev), "elsewhere")
	w.git(w.main, "worktree", "add", "-q", "-b", "stray", stray)
	orphan := filepath.Join(w.main, ".claude", "worktrees", "old")
	write(t, orphan+"/.git", "gitdir: /nowhere/.git/worktrees/old\n")
	w.git(w.dev, "init", "-q") // a scan folder that is itself a repo
	lanes, orphans, err := w.s.List(app.Scope{All: true})
	if err != nil || len(lanes) != 1 || lanes[0].Worktree.Path != stray {
		t.Fatalf("lanes: %+v, %v", lanes, err)
	}
	if len(orphans) != 1 || orphans[0] != orphan {
		t.Fatalf("orphans: %v", orphans)
	}
}

func TestScopeFollowsTheCurrentFolder(t *testing.T) {
	w := newWorld(t)
	lane := w.lane("x")
	repo := func(dir string) {
		w.git(w.dev, "init", "-q", dir)
		w.commit(dir)
		w.git(dir, "worktree", "add", "-q", "-b", "y", dir+"-y")
	}
	other := filepath.Join(w.dev, "group", "other")
	outside := filepath.Join(filepath.Dir(w.dev), "outside")
	repo(other)
	repo(outside)
	write(t, filepath.Join(w.main, "sub", "f"), "x")
	for here, want := range map[string]string{
		w.main:                       "app",
		filepath.Join(w.main, "sub"): "app",
		lane:                         "app",
		filepath.Dir(other):          "other",
		w.dev:                        "app other",
		outside:                      "outside",
		w.s.Root:                     "",
	} {
		lanes, _, err := w.s.List(app.Scope{Here: here})
		var names []string
		for _, l := range lanes {
			names = append(names, l.Repo.Name)
		}
		if got := strings.Join(names, " "); got != want || (err != nil) != (want == "") {
			t.Errorf("in %s: got %q, %v, want %q", here, got, err, want)
		}
	}
}

func TestCreate(t *testing.T) {
	w := newWorld(t)
	w.git(w.main, "branch", "old")
	if b := w.git(w.lane("old"), "branch", "--show-current"); b != "old" {
		t.Fatal(b)
	}
	for _, bad := range []string{"old", "../../escape", "-x", ""} {
		if _, err := w.s.Create("app", bad, "", "/", false); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	if _, err := w.s.Create("", "here", "", filepath.Join(w.s.Root, "app", "old"), false); err != nil {
		t.Errorf("from inside a lane: %v", err)
	}
	if _, err := w.s.Create("", "nowhere", "", "/", false); err == nil {
		t.Error("made a lane without a repo")
	}
}

// upstream pushes a new commit to the remote that the main clone hasn't seen.
func (w *world) upstream(n int) string {
	w.t.Helper()
	dir := filepath.Join(filepath.Dir(w.dev), "colleague")
	if !exists(dir) {
		w.git(w.dev, "clone", "-q", "-b", "main", w.git(w.main, "remote", "get-url", "origin"), dir)
	}
	for i := range n {
		w.git(dir, "branch", "-f", fmt.Sprintf("b%d", i))
	}
	head := w.commit(dir)
	w.git(dir, "push", "-q", "--all", "origin")
	return head
}

func TestCreateWhileOthersFetch(t *testing.T) {
	w := newWorld(t)
	for round := range 5 {
		head := w.upstream(20)
		var wg sync.WaitGroup
		for i := range 4 {
			wg.Go(func() { // another chat fetching everything
				_, _ = system.Run(time.Minute, w.main, "git", "fetch", "-q", "origin")
			})
			wg.Go(func() {
				made, err := w.s.Create("app", fmt.Sprintf("r%d-%d", round, i), "", "/", false)
				if err != nil {
					t.Errorf("round %d: %v", round, err)
					return
				}
				if made.Start != "origin/main" {
					t.Errorf("round %d: started from %s", round, made.Start)
				}
				if got, _ := system.Run(time.Minute, made.Path, "git", "rev-parse", "HEAD"); strings.TrimSpace(got) != head {
					t.Errorf("round %d: not on the newest commit", round)
				}
			})
		}
		wg.Wait()
	}
}

func TestCreateFetchesOnlyTheDefaultBranch(t *testing.T) {
	w := newWorld(t)
	w.upstream(3)
	w.lane("x")
	if refs := w.git(w.main, "branch", "-r", "--list", "origin/b*"); refs != "" {
		t.Errorf("also fetched %s", refs)
	}
}

func TestCreateSaysWhyFetchingFailed(t *testing.T) {
	w := newWorld(t)
	w.git(w.main, "remote", "set-url", "origin", "/no/such/remote")
	made, err := w.s.Create("app", "x", "", "/", false)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(made.Start, "origin/main (may be out of date") || !strings.Contains(made.Start, "/no/such/remote") {
		t.Errorf("unhelpful: %s", made.Start)
	}
}

func TestCreateWaitsForAHalfWrittenWorktree(t *testing.T) {
	w := newWorld(t)
	half := filepath.Join(w.main, ".git", "worktrees", "half")
	write(t, filepath.Join(half, "commondir"), "")
	write(t, filepath.Join(half, "HEAD"), "ref: refs/heads/half\n")
	write(t, filepath.Join(half, "gitdir"), filepath.Join(w.dev, "half", ".git")+"\n")
	if _, err := system.Run(time.Minute, w.main, "git", "worktree", "add", "-b", "probe", filepath.Join(w.dev, "probe")); err == nil {
		t.Skip("this git doesn't mind")
	}
	go func() {
		time.Sleep(250 * time.Millisecond)
		_ = os.WriteFile(filepath.Join(half, "commondir"), []byte("../..\n"), 0o600)
	}()
	made, err := w.s.Create("app", "x", "", "/", false)
	if err != nil {
		t.Fatal(err)
	}
	if got := w.git(made.Path, "branch", "--show-current"); got != "x" {
		t.Errorf("on branch %q", got)
	}
}

func TestCreateRetriesALostRace(t *testing.T) {
	w := newWorld(t)
	head := w.upstream(0)
	// Stand in for another fetch that is moving the branch right now.
	lock := filepath.Join(w.main, ".git", "refs", "remotes", "origin", "main.lock")
	write(t, lock, "")
	time.AfterFunc(600*time.Millisecond, func() { os.Remove(lock) })
	made, err := w.s.Create("app", "x", "", "/", false)
	if err != nil || made.Start != "origin/main" {
		t.Fatalf("%+v, %v", made, err)
	}
	if w.git(made.Path, "rev-parse", "HEAD") != head {
		t.Fatal("not on the newest commit")
	}
}

func TestCreateNoFetchSkipsRemote(t *testing.T) {
	w := newWorld(t)
	before := w.git(w.main, "rev-parse", "origin/main")
	w.upstream(0)
	made, err := w.s.Create("app", "offline", "", "/", true)
	if err != nil || made.Start != "origin/main" {
		t.Fatalf("%+v, %v", made, err)
	}
	if got := w.git(made.Path, "rev-parse", "HEAD"); got != before {
		t.Fatalf("got %s, want pre-fetch commit %s", got, before)
	}
}

func TestCleanMultipleLanesInSameRepo(t *testing.T) {
	w := newWorld(t)
	p1 := w.lane("one")
	p2 := w.lane("two")
	w.commit(p1)
	w.merge(p1)
	l1 := w.want(p1, domain.Finished, true)
	l2 := w.want(p2, domain.Empty, true)
	for i, c := range w.s.Clean([]domain.Lane{l1, l2}) {
		if c.Err != nil {
			t.Fatalf("lane %d: %v", i, c.Err)
		}
	}
	if exists(p1) || exists(p2) {
		t.Fatal("folders still there")
	}
}

func TestUnderFindsNestedReposInScannedRepoSubfolder(t *testing.T) {
	w := newWorld(t)
	// The scan folder w.dev is itself a git repo, and holds a nested repo below a subfolder.
	w.git(w.dev, "init", "-q")
	child := filepath.Join(w.dev, "group", "child")
	w.git(w.dev, "init", "-q", child)
	w.commit(child)
	wt := child + "-wt"
	w.git(child, "worktree", "add", "-q", "-b", "wt", wt)

	lanes, _, err := w.s.List(app.Scope{Here: filepath.Join(w.dev, "group")})
	if err != nil {
		t.Fatal(err)
	}
	if len(lanes) != 1 || lanes[0].Worktree.Path != wt {
		t.Fatalf("got %+v, want 1 lane at %s", lanes, wt)
	}
}

func TestUnderRespectsConfiguredScanFolders(t *testing.T) {
	w := newWorld(t)
	parent := filepath.Dir(w.dev)

	// Unscanned folder holding a repo must not be picked up when running outside a repo.
	unscanned := filepath.Join(parent, "unscanned")
	repoInUnscanned := filepath.Join(unscanned, "secret")
	w.git(parent, "init", "-q", repoInUnscanned)
	w.commit(repoInUnscanned)
	w.git(repoInUnscanned, "worktree", "add", "-q", "-b", "y", repoInUnscanned+"-y")

	if lanes, _, err := w.s.List(app.Scope{Here: unscanned}); err == nil || len(lanes) != 0 {
		t.Fatalf("unscanned folder: got %+v, %v; want error", lanes, err)
	}

	// Scan folder with a hidden component (like ~/.agents) must be found from its parent.
	hiddenScan := filepath.Join(parent, ".agents")
	hiddenRepo := filepath.Join(hiddenScan, "agent-repo")
	w.git(parent, "init", "-q", hiddenRepo)
	w.commit(hiddenRepo)
	hiddenWT := hiddenRepo + "-wt"
	w.git(hiddenRepo, "worktree", "add", "-q", "-b", "wt", hiddenWT)

	w.s.Repos = git.Repos{Scan: []string{w.s.Root, w.dev, hiddenScan}}
	lanes, _, err := w.s.List(app.Scope{Here: parent})
	if err != nil {
		t.Fatal(err)
	}
	foundHidden, foundUnscanned := false, false
	for _, l := range lanes {
		if l.Worktree.Path == hiddenWT {
			foundHidden = true
		}
		if l.Repo.Name == "secret" {
			foundUnscanned = true
		}
	}
	if !foundHidden {
		t.Fatalf("missed repo under hidden scan folder %s; lanes=%+v", hiddenScan, lanes)
	}
	if foundUnscanned {
		t.Fatalf("picked up unscanned repo from parent; lanes=%+v", lanes)
	}
}

func TestReposUnderOutAndCoverageAreFound(t *testing.T) {
	w := newWorld(t)
	for _, folder := range []string{"out", "coverage"} {
		repo := filepath.Join(w.dev, folder, "proj-"+folder)
		w.git(w.dev, "init", "-q", repo)
		w.commit(repo)
		w.git(repo, "worktree", "add", "-q", "-b", "wt", repo+"-wt")
	}
	lanes, _, err := w.s.List(app.Scope{All: true})
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]bool{}
	for _, l := range lanes {
		found[l.Repo.Name] = true
	}
	for _, want := range []string{"proj-out", "proj-coverage"} {
		if !found[want] {
			t.Errorf("missed repo %s; found=%v", want, found)
		}
	}
}

func TestMergedPRFollowedByOpenPRIsKept(t *testing.T) {
	w := newWorld(t)
	p := w.lane("x")
	head := w.commit(p)
	w.git(p, "push", "-q", "origin", "x")

	w.prs = []domain.PullRequest{{Number: 1, State: domain.Merged, Head: head}}
	before := w.want(p, domain.Finished, true)

	// A second PR is opened from the exact same commit (e.g. merged to staging, then opened to main).
	w.prs = []domain.PullRequest{
		{Number: 1, State: domain.Merged, Head: head},
		{Number: 2, State: domain.Open, Head: head},
	}
	w.want(p, domain.Review, false)
	if err := w.remove(before); err == nil {
		t.Fatal("clean removed a worktree with a newer open PR")
	}
	if !exists(p) {
		t.Fatal("folder deleted")
	}
}

type slowMachine struct {
	app.Machine
	done *atomic.Bool
}

func (m slowMachine) Running() []string {
	time.Sleep(50 * time.Millisecond)
	m.done.Store(true)
	return m.Machine.Running()
}

type orderedWorktrees struct {
	app.Worktrees
	t    *testing.T
	done *atomic.Bool
}

func (o orderedWorktrees) Evidence(lanes []domain.Lane) []domain.Evidence {
	raw := o.Worktrees.Evidence(lanes)
	wrapped := make([]domain.Evidence, len(raw))
	for i, ev := range raw {
		wrapped[i] = orderedEvidence{Evidence: ev, t: o.t, done: o.done}
	}
	return wrapped
}

type orderedEvidence struct {
	domain.Evidence
	t    *testing.T
	done *atomic.Bool
}

func (e orderedEvidence) assertAfterRunning(method string) {
	if !e.done.Load() {
		e.t.Errorf("%s ran before Machine.Running() returned", method)
	}
}

func (e orderedEvidence) HalfDone() (bool, error) {
	e.assertAfterRunning("HalfDone")
	return e.Evidence.HalfDone()
}
func (e orderedEvidence) ChangedFiles() ([]string, error) {
	e.assertAfterRunning("ChangedFiles")
	return e.Evidence.ChangedFiles()
}
func (e orderedEvidence) HiddenFile() (string, error) {
	e.assertAfterRunning("HiddenFile")
	return e.Evidence.HiddenFile()
}
func (e orderedEvidence) InDefaultBranch() (bool, error) {
	e.assertAfterRunning("InDefaultBranch")
	return e.Evidence.InDefaultBranch()
}

func TestRunningFinishesBeforeWorktreeChecks(t *testing.T) {
	w := newWorld(t)
	p := w.lane("x")
	w.commit(p)
	w.merge(p)

	var done atomic.Bool
	w.s.Machine = slowMachine{Machine: w, done: &done}
	w.s.Worktrees = orderedWorktrees{Worktrees: w.s.Worktrees, t: t, done: &done}

	l := w.want(p, domain.Finished, true)
	done.Store(false)
	if err := w.remove(l); err != nil {
		t.Fatal(err)
	}
}
