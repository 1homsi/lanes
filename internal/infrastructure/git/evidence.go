package git

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/1homsi/lanes/internal/domain"
)

// evidence implements domain.Evidence. It only reads.
type evidence struct {
	repo domain.Repo
	tree domain.Worktree
	prs  func() ([]domain.PullRequest, error)
	dir  string
}

// gitDir is where git keeps this worktree's own HEAD, index and history.
func (e *evidence) gitDir() (string, error) {
	if e.dir != "" {
		return e.dir, nil
	}
	dir, err := line(e.tree.Path, "rev-parse", "--absolute-git-dir")
	if err == nil {
		e.dir = dir
	}
	return dir, err
}

func (e *evidence) FolderExists() (bool, error) {
	_, err := os.Stat(e.tree.Path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

func (e *evidence) HalfDone() (bool, error) {
	dir, err := e.gitDir()
	if err != nil {
		return false, err
	}
	for _, f := range []string{"rebase-merge", "rebase-apply", "MERGE_HEAD", "CHERRY_PICK_HEAD", "REVERT_HEAD", "BISECT_LOG"} {
		if exists(filepath.Join(dir, f)) {
			return true, nil
		}
	}
	return false, nil
}

// ChangedFiles overrides any git setting that would hide some of them.
func (e *evidence) ChangedFiles() ([]string, error) {
	changed, _, err := e.status("--ignored=no")
	return changed, err
}

func (e *evidence) IgnoredFiles() ([]domain.IgnoredFile, error) {
	_, paths, err := e.status("--ignored=traditional")
	ignored := make([]domain.IgnoredFile, len(paths))
	for i, p := range paths {
		ignored[i] = domain.IgnoredFile{Path: p, Worthless: e.worthless(p)}
	}
	return ignored, err
}

func (e *evidence) status(mode string) (changed, ignored []string, err error) {
	out, err := run(e.tree.Path, "status", "--porcelain=v1", "-z", mode,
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

func (e *evidence) worthless(path string) bool {
	full := filepath.Join(e.tree.Path, path)
	info, err := os.Lstat(full)
	switch {
	case err != nil:
		return false
	case info.Mode()&fs.ModeSymlink != 0:
		return true
	case info.IsDir():
		return !hasFiles(full)
	case info.Mode().IsRegular() && info.Size() <= 1<<20:
		mine, err1 := os.ReadFile(full)
		theirs, err2 := os.ReadFile(filepath.Join(e.repo.Main, path))
		return err1 == nil && err2 == nil && bytes.Equal(mine, theirs)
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

// HiddenFile finds a file marked assume-unchanged or skip-worktree. Sparse
// checkouts mark absent files the same way, and those are fine.
func (e *evidence) HiddenFile() (string, error) {
	out, err := run(e.tree.Path, "ls-files", "-v", "-z")
	if err != nil {
		return "", err
	}
	for f := range strings.SplitSeq(out, "\x00") {
		if len(f) < 3 || (f[0] != 'S' && (f[0] < 'a' || f[0] > 'z')) {
			continue
		}
		if exists(filepath.Join(e.tree.Path, f[2:])) {
			return f[2:], nil
		}
	}
	return "", nil
}

func (e *evidence) HasSubmodules() (bool, error) {
	dir, err := e.gitDir()
	return err == nil && exists(filepath.Join(dir, "modules")), err
}

func (e *evidence) LastUsed() (time.Time, error) {
	var last time.Time
	dir, err := e.gitDir()
	if err != nil {
		return last, err
	}
	for _, f := range []string{"HEAD", "index", "logs/HEAD"} {
		if info, err := os.Stat(filepath.Join(dir, f)); err == nil && info.ModTime().After(last) {
			last = info.ModTime()
		}
	}
	if last.IsZero() {
		return last, errors.New("no timestamps")
	}
	return last, nil
}

func (e *evidence) InDefaultBranch() (bool, error) {
	base := defaultBranch(e.tree.Path)
	if base == "" {
		return false, nil
	}
	return isAncestor(e.tree.Path, e.tree.Head, base)
}

func (e *evidence) CommittedHere() (bool, error) {
	out, err := run(e.tree.Path, "log", "-g", "--format=%gs", "HEAD")
	if err != nil {
		return false, err
	}
	for entry := range strings.SplitSeq(out, "\n") {
		for _, verb := range []string{"commit", "cherry-pick", "am:", "revert"} {
			if strings.HasPrefix(entry, verb) {
				return true, nil
			}
		}
	}
	return false, nil
}

func (e *evidence) UnpushedCommits() (int, error) {
	return count(e.tree.Path, e.tree.Head, "--not", "--remotes")
}

func (e *evidence) StrandedCommits() (int, error) {
	out, err := run(e.tree.Path, "log", "-g", "--format=%H", "HEAD")
	if err != nil {
		return 0, err
	}
	return count(e.tree.Path, append(strings.Fields(out), "--not", "--branches", "--remotes", "--tags")...)
}

func (e *evidence) HeadStranded() (bool, error) {
	n, err := count(e.repo.Main, e.tree.Head, "--not", "--branches", "--remotes", "--tags")
	return n > 0, err
}

func (e *evidence) PullRequests() ([]domain.PullRequest, error) {
	return e.prs()
}

func (e *evidence) PartOf(commit string) bool {
	in, err := isAncestor(e.tree.Path, e.tree.Head, commit)
	return in && err == nil
}
