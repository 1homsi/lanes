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
	info *repoInfo
	// newer maps commits to a newer lane that contains them.
	newer func() (map[string]string, error)
	dir   string
}

// gitDir is where git keeps this worktree's own HEAD, index and history.
func (e *evidence) gitDir() (string, error) {
	if e.dir != "" {
		return e.dir, nil
	}
	if dir, ok := readGitDirFile(filepath.Join(e.tree.Path, ".git"), e.tree.Path); ok {
		e.dir = dir
		return dir, nil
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

func (e *evidence) IgnoredFiles() ([]string, error) {
	_, paths, err := e.status("--ignored=traditional")
	return paths, err
}

func (e *evidence) WorthlessIgnored(path string) bool {
	return e.worthless(path)
}

func (e *evidence) IgnoredBytes(path string, enough int64) (int64, error) {
	var total int64
	err := filepath.WalkDir(filepath.Join(e.tree.Path, path), func(_ string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if total += info.Size(); total > enough {
			return fs.SkipAll
		}
		return nil
	})
	return total, err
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
		mainPath := filepath.Join(e.repo.Main, path)
		mainInfo, err := os.Stat(mainPath)
		if err != nil || !mainInfo.Mode().IsRegular() || mainInfo.Size() != info.Size() {
			return false
		}
		mine, err1 := os.ReadFile(full)
		theirs, err2 := os.ReadFile(mainPath)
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
	if dir, err := e.gitDir(); err == nil {
		if hidden, ok := hiddenFileFromIndex(filepath.Join(dir, "index"), e.tree.Path); ok {
			return hidden, nil
		}
	}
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
	var base string
	if e.info != nil {
		if e.info.baseOID != "" && e.tree.Head == e.info.baseOID {
			return true, nil
		}
		base = e.info.baseRef
	} else {
		base = defaultBranch(e.tree.Path)
	}
	if base == "" {
		return false, nil
	}
	return isAncestor(e.tree.Path, e.tree.Head, base)
}

func (e *evidence) CommittedHere() (bool, error) {
	if dir, err := e.gitDir(); err == nil {
		if data, err := os.ReadFile(filepath.Join(dir, "logs", "HEAD")); err == nil {
			for entry := range strings.SplitSeq(string(data), "\n") {
				_, msg, ok := strings.Cut(entry, "\t")
				if !ok {
					continue
				}
				if hasCommitVerb(msg) {
					return true, nil
				}
			}
			return false, nil
		}
	}
	out, err := run(e.tree.Path, "log", "-g", "--format=%gs", "HEAD")
	if err != nil {
		return false, err
	}
	for entry := range strings.SplitSeq(out, "\n") {
		if hasCommitVerb(entry) {
			return true, nil
		}
	}
	return false, nil
}

func hasCommitVerb(entry string) bool {
	for _, verb := range []string{"commit", "cherry-pick", "am:", "revert"} {
		if strings.HasPrefix(entry, verb) {
			return true
		}
	}
	return false
}

func (e *evidence) UnpushedCommits() (int, error) {
	if e.info != nil && e.info.remoteOIDs[e.tree.Head] {
		return 0, nil
	}
	return count(e.tree.Path, e.tree.Head, "--not", "--remotes")
}

func (e *evidence) NewerLane() (string, error) {
	newer, err := e.newer()
	return newer[e.tree.Head], err
}

func (e *evidence) StrandedCommits() (int, error) {
	out, err := run(e.tree.Path, "log", "-g", "--format=%H", "HEAD")
	if err != nil {
		return 0, err
	}
	return count(e.tree.Path, append(strings.Fields(out), "--not", "--branches", "--remotes", "--tags")...)
}

func (e *evidence) HeadStranded() (bool, error) {
	if e.info != nil && e.info.allRefOIDs[e.tree.Head] {
		return false, nil
	}
	out, err := line(e.repo.Main, "rev-list", "--max-count=1", e.tree.Head, "--not", "--branches", "--remotes", "--tags")
	return out != "", err
}

func (e *evidence) PullRequests() ([]domain.PullRequest, error) {
	return e.prs()
}

func (e *evidence) PartOf(commit string) bool {
	in, err := isAncestor(e.tree.Path, e.tree.Head, commit)
	return in && err == nil
}
