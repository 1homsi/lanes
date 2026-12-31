// Package domain holds the rules of lanes: what state a worktree is in and
// whether it may be deleted. It never touches git, the disk or the network.
package domain

import "strings"

// Repo is a repository together with every worktree git has on record for it,
// wherever on disk those are.
type Repo struct {
	Name      string
	Main      string // path of the main worktree
	Worktrees []Worktree
}

// Worktree is a linked worktree; the main one is never included.
type Worktree struct {
	Path   string
	Head   string
	Branch string // empty when detached
	Locked bool
}

// State says what lanes believes about a worktree. Only Finished, Empty and
// Gone can ever be removed. When a check fails, the answer is Unsure.
type State string

const (
	Finished State = "finished" // merged, or contained in a newer lane
	Empty    State = "empty"    // nothing was ever committed
	Gone     State = "gone"     // the folder no longer exists, only git's record
	Review   State = "review"   // open pull request
	Dirty    State = "dirty"    // uncommitted changes
	Unpushed State = "unpushed" // commits that are on no remote
	Pushed   State = "pushed"   // pushed, but not known to be merged
	Leftover State = "leftover" // done, but holds too many ignored files to copy aside
	InUse    State = "in-use"   // locked, or a process is running inside
	Unsure   State = "unsure"
)

// Lane is a worktree plus the verdict on it.
type Lane struct {
	Repo      Repo
	Worktree  Worktree
	State     State
	Note      string
	Removable bool
	Ignored   []string // ignored files a person might miss, copied aside before removal
}

// Within reports whether path is dir or somewhere below it.
func Within(path, dir string) bool {
	return path == dir || strings.HasPrefix(path, strings.TrimSuffix(dir, "/")+"/")
}
