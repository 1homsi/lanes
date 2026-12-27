package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// State says what lanes believes about a worktree. Only Finished, Empty and
// Gone can ever be removed. When a check fails, the answer is Unsure.
type State string

const (
	Finished State = "finished" // merged, nothing left to lose
	Empty    State = "empty"    // nothing was ever committed
	Gone     State = "gone"     // the folder no longer exists, only git's record
	Review   State = "review"   // open pull request
	Dirty    State = "dirty"    // uncommitted changes
	Unpushed State = "unpushed" // commits that are on no remote
	Pushed   State = "pushed"   // pushed, but not known to be merged
	Leftover State = "leftover" // merged, but holds ignored files worth a look
	InUse    State = "in-use"   // locked, or a process is running inside
	Unsure   State = "unsure"
)

// Lane is a worktree plus the verdict on it.
type Lane struct {
	Repo      string   `json:"repo"`
	Path      string   `json:"path"`
	Branch    string   `json:"branch,omitempty"`
	State     State    `json:"state"`
	Note      string   `json:"note"`
	Removable bool     `json:"removable"`
	Ignored   []string `json:"ignored,omitempty"`
	SizeKB    int64    `json:"size_kb,omitempty"`

	repo Repo
	head string
}

// Inspector holds what is shared between inspections in one run.
type Inspector struct {
	Config Config
	Now    time.Time
	// Busy lists the working folders of running processes; nil if unknown.
	Busy []string
	// PRs looks up the pull requests opened from a branch.
	PRs func(dir, branch string) ([]PR, error)
}

// PR is a pull request as reported by gh.
type PR struct {
	Number int    `json:"number"`
	State  string `json:"state"`
	Head   string `json:"headRefOid"`
}

func newInspector(c Config) *Inspector {
	return &Inspector{Config: c, Now: time.Now(), Busy: processDirs(), PRs: githubPRs}
}

// Inspect only reads. Checks run from "someone is using this" to "this is
// done", and the first one that applies wins.
func (in *Inspector) Inspect(r Repo, w Worktree) Lane {
	l := Lane{Repo: r.Name, Path: w.Path, Branch: w.Branch, repo: r, head: w.Head}
	verdict := func(s State, format string, args ...any) Lane {
		l.State, l.Note = s, fmt.Sprintf(format, args...)
		return l
	}
	unsure := func(what string, err error) Lane {
		msg, _, _ := strings.Cut(err.Error(), "\n")
		return verdict(Unsure, "couldn't check %s: %s", what, msg)
	}

	if w.Locked {
		return verdict(InUse, "locked")
	}
	if _, err := os.Stat(w.Path); errors.Is(err, fs.ErrNotExist) {
		return in.gone(l, r, w)
	} else if err != nil {
		return unsure("the folder", err)
	}
	if in.Busy == nil {
		return verdict(Unsure, "couldn't tell whether anything is running here")
	}
	for _, dir := range in.Busy {
		if within(dir, w.Path) {
			return verdict(InUse, "a program is running here")
		}
	}
	for _, other := range r.Worktrees {
		if other.Path != w.Path && within(other.Path, w.Path) {
			return verdict(InUse, "another worktree lives inside it")
		}
	}

	gitDir, err := gitLine(w.Path, "rev-parse", "--absolute-git-dir")
	if err != nil {
		return unsure("git", err)
	}
	for _, f := range []string{"rebase-merge", "rebase-apply", "MERGE_HEAD", "CHERRY_PICK_HEAD", "REVERT_HEAD", "BISECT_LOG"} {
		if exists(filepath.Join(gitDir, f)) {
			return verdict(Dirty, "a merge, rebase or similar is half done")
		}
	}

	changed, ignored, err := status(w.Path)
	if err != nil {
		return unsure("for changes", err)
	}
	if n := len(changed); n > 0 {
		return verdict(Dirty, "%s", plural(n, "unsaved file"))
	}
	if hidden, err := hiddenFiles(w.Path); err != nil {
		return unsure("for hidden changes", err)
	} else if hidden != "" {
		return verdict(Unsure, "git is told not to report changes to %s", hidden)
	}
	if exists(filepath.Join(gitDir, "modules")) {
		return verdict(Unsure, "has submodules, remove it by hand")
	}
	l.Ignored = in.keepsakes(r.Main, w.Path, ignored)

	idle := in.Now.Sub(lastUsed(gitDir))
	finish := func(note string) Lane {
		if n := len(l.Ignored); n > 0 {
			return verdict(Leftover, "%s, but has ignored files: %s", note, summary(l.Ignored))
		}
		if quiet := hours(in.Config.QuietHours); idle < quiet {
			return verdict(Finished, "%s, used %s ago, so leaving it for now", note, short(idle))
		}
		l.Removable = true
		return verdict(Finished, "%s", note)
	}

	base := defaultBranch(w.Path)
	if base != "" {
		merged, err := isAncestor(w.Path, w.Head, base)
		if err != nil {
			return unsure("whether it's merged", err)
		}
		if merged {
			worked, err := committedHere(w.Path)
			if err != nil {
				return unsure("its history", err)
			}
			if worked {
				if w.Branch == "" {
					if n, err := strandedCommits(w.Path); err != nil {
						return unsure("its history", err)
					} else if n > 0 {
						return verdict(Unpushed, "%s on no branch", plural(n, "commit"))
					}
				}
				return finish("merged")
			}
			if len(l.Ignored) > 0 {
				return verdict(Leftover, "nothing committed, but has ignored files: %s", summary(l.Ignored))
			}
			if wait := hours(in.Config.EmptyDays * 24); idle < wait {
				return verdict(Empty, "nothing committed yet, used %s ago", short(idle))
			}
			l.Removable = true
			return verdict(Empty, "nothing committed, untouched for %s", short(idle))
		}
	}

	count, err := gitLine(w.Path, "rev-list", "--count", w.Head, "--not", "--remotes")
	if err != nil {
		return unsure("for unpushed commits", err)
	}
	unpushed := count != "0"
	fallback := func(note string) Lane {
		if unpushed {
			return verdict(Unpushed, "%s commit(s) not on any remote%s", count, note)
		}
		return verdict(Pushed, "pushed, not merged%s", note)
	}
	if w.Branch == "" {
		return fallback("")
	}
	prs, err := in.PRs(w.Path, w.Branch)
	if err != nil {
		return fallback(" (couldn't check GitHub)")
	}
	for _, pr := range prs {
		if pr.State == "OPEN" {
			return verdict(Review, "in review #%d", pr.Number)
		}
	}
	note := ""
	for _, pr := range prs {
		switch pr.State {
		case "MERGED":
			// A squash merge leaves no trace in git, so compare with what was
			// merged. If that commit isn't here, isAncestor fails: not proven.
			same := pr.Head == w.Head
			if !same {
				same, _ = isAncestor(w.Path, w.Head, pr.Head)
			}
			if same {
				return finish(fmt.Sprintf("merged in #%d", pr.Number))
			}
			note = fmt.Sprintf(", #%d was merged but this copy differs", pr.Number)
		case "CLOSED":
			if note == "" {
				note = fmt.Sprintf(", #%d was closed", pr.Number)
			}
		}
	}
	return fallback(note)
}

// gone handles a worktree whose folder has disappeared. Dropping git's record
// also drops a detached HEAD, so its commit must be reachable some other way.
func (in *Inspector) gone(l Lane, r Repo, w Worktree) Lane {
	l.State, l.Note = Gone, "folder no longer exists"
	if strings.HasPrefix(w.Path, "/Volumes/") {
		l.Note = "on a drive that isn't connected"
		return l
	}
	if w.Branch == "" {
		n, err := gitLine(r.Main, "rev-list", "--count", w.Head, "--not", "--branches", "--remotes", "--tags")
		if err != nil || n != "0" {
			l.Note = "folder no longer exists, but its commits are on no branch"
			return l
		}
	}
	l.Removable = true
	return l
}

// status returns changed and untracked files, and ignored ones, overriding any
// git setting that would hide some of them.
func status(dir string) (changed, ignored []string, err error) {
	out, err := git(dir, "status", "--porcelain=v1", "-z", "--ignored=traditional",
		"--untracked-files=normal", "--ignore-submodules=none")
	if err != nil {
		return nil, nil, err
	}
	fields := strings.Split(out, "\x00")
	for i := 0; i < len(fields); i++ {
		f := fields[i]
		if len(f) < 4 {
			continue
		}
		if f[:2] == "!!" {
			ignored = append(ignored, f[3:])
			continue
		}
		changed = append(changed, f[3:])
		if strings.ContainsAny(f[:2], "RC") {
			i++ // renames and copies carry the old name as an extra field
		}
	}
	return changed, ignored, nil
}

// hiddenFiles finds a file marked assume-unchanged or skip-worktree, whose
// edits `git status` never reports. Sparse checkouts mark absent files the same
// way, and those are fine.
func hiddenFiles(dir string) (string, error) {
	out, err := git(dir, "ls-files", "-v", "-z")
	if err != nil {
		return "", err
	}
	for f := range strings.SplitSeq(out, "\x00") {
		if len(f) < 3 || (f[0] != 'S' && (f[0] < 'a' || f[0] > 'z')) {
			continue
		}
		if exists(filepath.Join(dir, f[2:])) {
			return f[2:], nil
		}
	}
	return "", nil
}

var disposable = []string{
	"node_modules", "target", "dist", "build", "out", "coverage", "__pycache__",
	".next", ".nuxt", ".output", ".turbo", ".vite", ".cache", ".astro",
	".svelte-kit", ".wrangler", ".terraform", ".pnpm-store", ".pytest_cache",
	".ruff_cache", ".mypy_cache", ".venv", "test-results", ".DS_Store",
}

// keepsakes returns the ignored paths a person might miss: those that aren't
// known build output, a link, or an exact copy of the main worktree's file.
func (in *Inspector) keepsakes(main, dir string, ignored []string) []string {
	var keep []string
	for _, p := range ignored {
		if in.isDisposable(p) {
			continue
		}
		full := filepath.Join(dir, p)
		info, err := os.Lstat(full)
		if err == nil {
			if info.Mode()&fs.ModeSymlink != 0 {
				continue
			}
			if info.IsDir() && !hasFiles(full) {
				continue
			}
			if info.Mode().IsRegular() && sameFile(full, filepath.Join(main, p), info.Size()) {
				continue
			}
		}
		keep = append(keep, p)
	}
	return keep
}

func (in *Inspector) isDisposable(p string) bool {
	p = strings.TrimSuffix(p, "/")
	if strings.HasSuffix(p, ".log") || strings.HasSuffix(p, ".tsbuildinfo") {
		return true
	}
	parts := strings.Split(p, "/")
	for _, list := range [][]string{disposable, in.Config.Disposable} {
		for _, d := range list {
			d = strings.Trim(d, "/")
			if strings.Contains(d, "/") {
				if within(p, d) {
					return true
				}
				continue
			}
			for _, part := range parts {
				if d != "" && part == d {
					return true
				}
			}
		}
	}
	return false
}

func hasFiles(dir string) bool {
	found := false
	err := filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			found = true
			return fs.SkipAll
		}
		return nil
	})
	return found || err != nil
}

func sameFile(a, b string, size int64) bool {
	if size > 1<<20 {
		return false
	}
	x, errA := os.ReadFile(a)
	y, errB := os.ReadFile(b)
	return errA == nil && errB == nil && bytes.Equal(x, y)
}

func defaultBranch(dir string) string {
	if ref, err := gitLine(dir, "symbolic-ref", "-q", "refs/remotes/origin/HEAD"); err == nil && ref != "" {
		if _, err := git(dir, "rev-parse", "-q", "--verify", ref+"^{commit}"); err == nil {
			return ref
		}
	}
	for _, ref := range []string{"refs/remotes/origin/main", "refs/remotes/origin/master"} {
		if _, err := git(dir, "rev-parse", "-q", "--verify", ref+"^{commit}"); err == nil {
			return ref
		}
	}
	return ""
}

// committedHere tells a merged lane from a brand new one. Both sit on a commit
// that main already has; only the first has commits in its own history.
func committedHere(dir string) (bool, error) {
	out, err := git(dir, "log", "-g", "--format=%gs", "HEAD")
	if err != nil {
		return false, err
	}
	for line := range strings.SplitSeq(out, "\n") {
		for _, verb := range []string{"commit", "cherry-pick", "am:", "revert"} {
			if strings.HasPrefix(line, verb) {
				return true, nil
			}
		}
	}
	return false, nil
}

// strandedCommits counts commits made on a detached HEAD that nothing else
// points to. Their only record goes away with the worktree.
func strandedCommits(dir string) (int, error) {
	out, err := git(dir, "log", "-g", "--format=%H", "HEAD")
	if err != nil {
		return 0, err
	}
	args := append([]string{"rev-list"}, strings.Fields(out)...)
	out, err = git(dir, append(args, "--not", "--branches", "--remotes", "--tags")...)
	return len(strings.Fields(out)), err
}

func lastUsed(gitDir string) time.Time {
	var last time.Time
	for _, f := range []string{"HEAD", "index", "logs/HEAD"} {
		if info, err := os.Stat(filepath.Join(gitDir, f)); err == nil && info.ModTime().After(last) {
			last = info.ModTime()
		}
	}
	return last
}

// processDirs returns the working folder of every process we can see. lsof
// exits non-zero when it can't read some of them, so only its output counts.
func processDirs() []string {
	out, _ := run(20*time.Second, "", "lsof", "-w", "-d", "cwd", "-Fn")
	var dirs []string
	for line := range strings.SplitSeq(out, "\n") {
		if dir, ok := strings.CutPrefix(line, "n/"); ok {
			dirs = append(dirs, "/"+dir)
		}
	}
	return dirs
}

var githubURL = regexp.MustCompile(`github[^:/]*[:/]+([^/]+/[^/]+?)(\.git)?/?$`)

func githubPRs(dir, branch string) ([]PR, error) {
	url, err := gitLine(dir, "remote", "get-url", "origin")
	if err != nil {
		return nil, err
	}
	m := githubURL.FindStringSubmatch(url)
	if m == nil {
		return nil, errors.New("not on GitHub")
	}
	out, err := run(30*time.Second, dir, "gh", "pr", "list", "-R", m[1], "--head", branch,
		"--state", "all", "--limit", "20", "--json", "number,state,headRefOid")
	if err != nil {
		return nil, err
	}
	var prs []PR
	return prs, json.Unmarshal([]byte(out), &prs)
}

func within(path, dir string) bool {
	return path == dir || strings.HasPrefix(path, strings.TrimSuffix(dir, "/")+"/")
}

func exists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}

func hours(h float64) time.Duration { return time.Duration(h * float64(time.Hour)) }
