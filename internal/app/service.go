// Package app carries out what a user asks for: list, make and clean lanes, and
// clear old build folders.
package app

import (
	"time"

	"github.com/1homsi/lanes/internal/domain"
)

// Repos finds repositories.
type Repos interface {
	// All searches the scan folders. Orphans are worktree folders whose
	// repository no longer knows about them.
	All() (repos []domain.Repo, orphans []string)
	// Named finds repositories whose name matches name without inspecting
	// unrelated repositories.
	Named(name string) []domain.Repo
	// Under finds the repository that dir belongs to, or repositories under dir.
	Under(dir string) (repos []domain.Repo, orphans []string)
	// At returns the repository that a folder belongs to.
	At(dir string) (domain.Repo, error)
}

// Worktrees reads and changes worktrees.
type Worktrees interface {
	// Evidence returns one per lane, in order. Asking for many at once lets
	// slow lookups be shared.
	Evidence([]domain.Lane) []domain.Evidence
	// Add makes a worktree and says what it started from. It refuses to touch
	// a path that exists. An empty from means the default branch. When noFetch
	// is true, Add skips fetching from origin.
	Add(repo domain.Repo, path, branch, from string, noFetch bool) (start string, err error)
	// Refresh brings the default branch up to date with origin.
	Refresh(domain.Repo) error
	// Remove deletes a worktree without forcing, and leaves its branch.
	Remove(domain.Repo, domain.Worktree) error
}

// Machine knows about this computer.
type Machine interface {
	// Running lists the folders and files running programs were started in and
	// from, leaving out folders that only hold an agent's idle tool servers; nil
	// if unknown.
	Running() []string
	DiskUseKB(path string) int64
	RemoveIfEmpty(dir string)
}

// Copies keeps ignored files from lanes that were removed.
type Copies interface {
	// Save copies paths, relative to the lane, and returns the new folder. When
	// it fails it leaves nothing behind.
	Save(lane domain.Lane, paths []string, at time.Time) (folder string, err error)
	// DropBefore deletes the copies made before then.
	DropBefore(then time.Time) error
}

// Service is the application. Root is the folder new lanes go in.
type Service struct {
	Repos        Repos
	Worktrees    Worktrees
	BuildFolders Builds
	Machine      Machine
	Copies       Copies
	Agents       Agents
	Rules        domain.Rules
	Root         string
	Now          func() time.Time
}

func (s *Service) moment() domain.Moment {
	return domain.Moment{Now: s.Now(), Running: s.Machine.Running()}
}
