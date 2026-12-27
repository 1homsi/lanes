package git

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/1homsi/lanes/internal/domain"
	"github.com/1homsi/lanes/internal/infrastructure/github"
	"github.com/1homsi/lanes/internal/infrastructure/system"
	"github.com/1homsi/lanes/internal/parallel"
)

// Worktrees implements app.Worktrees.
type Worktrees struct {
	// PullRequests looks up many branches at once.
	PullRequests func([]github.Branch) map[github.Branch]github.Answer
}

// repoInfo holds per-repository facts gathered once and shared across all of a
// repo's worktrees.
type repoInfo struct {
	remote     string
	baseRef    string
	baseOID    string
	remoteOIDs map[string]bool
	allRefOIDs map[string]bool
}

func loadRepoInfo(main string) repoInfo {
	var info repoInfo
	info.remote, _ = line(main, "remote", "get-url", "origin")

	out, err := run(main, "show-ref")
	if err != nil {
		info.baseRef = defaultBranch(main)
		return info
	}
	refs := make(map[string]string)
	info.remoteOIDs = make(map[string]bool)
	info.allRefOIDs = make(map[string]bool)
	for l := range strings.SplitSeq(out, "\n") {
		oid, ref, ok := strings.Cut(l, " ")
		if !ok || oid == "" || ref == "" {
			continue
		}
		refs[ref] = oid
		if strings.HasPrefix(ref, "refs/remotes/") {
			info.remoteOIDs[oid] = true
			info.allRefOIDs[oid] = true
		} else if strings.HasPrefix(ref, "refs/heads/") || strings.HasPrefix(ref, "refs/tags/") {
			info.allRefOIDs[oid] = true
		}
	}

	candidates := []string{"refs/remotes/origin/main", "refs/remotes/origin/master"}
	if headRef := readOriginHead(main); headRef != "" {
		candidates = append([]string{headRef}, candidates...)
	} else if ref, err := line(main, "symbolic-ref", "-q", "refs/remotes/origin/HEAD"); err == nil && ref != "" {
		candidates = append([]string{ref}, candidates...)
	}
	for _, ref := range candidates {
		if oid, ok := refs[ref]; ok {
			info.baseRef = ref
			info.baseOID = oid
			break
		}
	}
	return info
}

func readOriginHead(main string) string {
	common, ok := commonDir(main)
	if !ok {
		return ""
	}
	data, err := os.ReadFile(filepath.Join(common, "refs", "remotes", "origin", "HEAD"))
	if err != nil {
		return ""
	}
	ref, ok := strings.CutPrefix(strings.TrimSpace(string(data)), "ref: ")
	if !ok {
		return ""
	}
	return ref
}

// Evidence starts looking up pull requests for all lanes in the background, so
// GitHub answers while git is being asked everything else.
func (t Worktrees) Evidence(lanes []domain.Lane) []domain.Evidence {
	infos := map[string]*repoInfo{} // by main worktree
	for _, l := range lanes {
		infos[l.Repo.Main] = nil
	}
	mains := slices.Collect(maps.Keys(infos))
	loaded := make([]repoInfo, len(mains))
	parallel.Do(len(mains), 8, func(i int) {
		loaded[i] = loadRepoInfo(mains[i])
	})
	for i, m := range mains {
		infos[m] = &loaded[i]
	}
	var ask []github.Branch
	cached := map[github.Branch][]domain.PullRequest{}
	for _, l := range lanes {
		info := infos[l.Repo.Main]
		if l.Worktree.Branch != "" && !l.Worktree.Locked && exists(l.Worktree.Path) &&
			(info.baseOID == "" || l.Worktree.Head != info.baseOID) {
			b := github.Branch{Remote: info.remote, Name: l.Worktree.Branch, Commit: l.Worktree.Head}
			if prs, ok := github.CachedMerged(b); ok {
				cached[b] = prs
				continue
			}
			ask = append(ask, b)
		}
	}
	answers := make(chan map[github.Branch]github.Answer, 1)
	if len(ask) > 0 {
		go func() { answers <- t.PullRequests(ask) }()
	} else {
		answers <- nil
	}
	wait := sync.OnceValue(func() map[github.Branch]github.Answer { return <-answers })

	all := make([]domain.Evidence, len(lanes))
	for i, l := range lanes {
		info := infos[l.Repo.Main]
		b := github.Branch{Remote: info.remote, Name: l.Worktree.Branch, Commit: l.Worktree.Head}
		all[i] = &evidence{repo: l.Repo, tree: l.Worktree, info: info, prs: func() ([]domain.PullRequest, error) {
			if prs, ok := cached[b]; ok {
				return prs, nil
			}
			a, ok := wait()[b]
			if !ok {
				return nil, errors.New("not looked up")
			}
			return a.PullRequests, a.Err
		}}
	}
	return all
}

// Add reuses the branch if it exists. Otherwise it fetches (unless noFetch is
// true) and starts a new one from the remote's default branch.
func (Worktrees) Add(r domain.Repo, path, branch, from string, noFetch bool) (string, error) {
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
		_, err = system.Run(10*time.Minute, r.Main, "git", "-c", "checkout.workers=0", "worktree", "add", path, branch)
		return "existing branch " + branch, err
	}
	stale := ""
	if from == "" {
		base := defaultBranch(r.Main)
		if !noFetch {
			if _, err := run(r.Main, "remote", "get-url", "origin"); err == nil {
				if err := fetchDefault(r.Main, base); err != nil {
					stale = fmt.Sprintf(" (may be out of date, fetching failed: %s)", reason(err))
				} else if base == "" {
					base = defaultBranch(r.Main)
				}
			}
		}
		if from = base; from == "" {
			from = "HEAD"
		}
	}
	_, err := system.Run(10*time.Minute, r.Main, "git", "-c", "checkout.workers=0", "worktree", "add", "--no-track", "-b", branch, path, from)
	return strings.TrimPrefix(from, "refs/remotes/") + stale, err
}

// fetchDefault updates only the default branch: fetching every branch of a busy
// repo can take minutes. Two fetches at once can both try to move the branch,
// and git fails the loser even though the branch is now up to date, so a lost
// race is tried again.
func fetchDefault(dir, base string) error {
	// Leave FETCH_HEAD alone, since another chat may be about to merge it.
	args := []string{"fetch", "-q", "--no-tags", "--no-auto-maintenance",
		"--no-recurse-submodules", "--no-write-fetch-head", "origin"}
	if branch, ok := strings.CutPrefix(base, "refs/remotes/origin/"); ok {
		args = append(args, "refs/heads/"+branch)
	}
	var err error
	for try := range 5 {
		time.Sleep(time.Duration(try) * 200 * time.Millisecond)
		_, err = system.Run(2*time.Minute, dir, "git", args...)
		if err == nil || !lostRace(err) {
			return err
		}
	}
	return err
}

func lostRace(err error) bool {
	msg := err.Error()
	return strings.Contains(msg, "cannot lock ref") || strings.Contains(msg, ".lock': File exists")
}

// reason picks the line of git's output that says what went wrong.
func reason(err error) string {
	first, _, _ := strings.Cut(err.Error(), "\n")
	for l := range strings.SplitSeq(err.Error(), "\n") {
		if strings.HasPrefix(l, "error: ") || strings.HasPrefix(l, "fatal: ") {
			return l
		}
	}
	return first
}

// Remove never forces, so git gets the last word on uncommitted changes.
func (Worktrees) Remove(r domain.Repo, w domain.Worktree) error {
	_, err := system.Run(15*time.Minute, r.Main, "git", "worktree", "remove", w.Path)
	return err
}
