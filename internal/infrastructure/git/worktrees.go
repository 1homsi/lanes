package git

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/1homsi/lanes/internal/domain"
	"github.com/1homsi/lanes/internal/infrastructure/system"
)

// Worktrees implements app.Worktrees.
type Worktrees struct {
	// PullRequests looks up those opened from a branch of a remote.
	PullRequests func(remote, branch string) ([]domain.PullRequest, error)
}

// Evidence gathers facts about one worktree as they are asked for.
func (t Worktrees) Evidence(r domain.Repo, w domain.Worktree) domain.Evidence {
	return &evidence{repo: r, tree: w, pullRequests: t.PullRequests}
}

// Add reuses the branch if it exists. Otherwise it fetches and starts a new one
// from the remote's default branch.
func (Worktrees) Add(r domain.Repo, path, branch, from string) (string, error) {
	if _, err := run(r.Main, "check-ref-format", "--branch", branch); err != nil {
		return "", fmt.Errorf("%q can't be used as a branch name", branch)
	}
	if exists(path) {
		return "", fmt.Errorf("%s already exists", path)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", err
	}
	if _, err := run(r.Main, "rev-parse", "-q", "--verify", "refs/heads/"+branch); err == nil {
		if from != "" {
			return "", fmt.Errorf("branch %s already exists, so --from can't apply", branch)
		}
		_, err = system.Run(10*time.Minute, r.Main, "git", "worktree", "add", path, branch)
		return "existing branch " + branch, err
	}
	stale := ""
	if from == "" {
		if _, err := run(r.Main, "remote", "get-url", "origin"); err == nil {
			if _, err := system.Run(2*time.Minute, r.Main, "git", "fetch", "-q", "origin"); err != nil {
				stale = " (couldn't fetch, so it may be out of date)"
			}
		}
		if from = defaultBranch(r.Main); from == "" {
			from = "HEAD"
		}
	}
	_, err := system.Run(10*time.Minute, r.Main, "git", "worktree", "add", "--no-track", "-b", branch, path, from)
	return strings.TrimPrefix(from, "refs/remotes/") + stale, err
}

// Remove never forces, so git gets the last word on uncommitted changes.
func (Worktrees) Remove(r domain.Repo, w domain.Worktree) error {
	_, err := system.Run(15*time.Minute, r.Main, "git", "worktree", "remove", w.Path)
	return err
}
