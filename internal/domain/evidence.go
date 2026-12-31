package domain

import "time"

// Evidence answers questions about one worktree. The judge asks only what it
// needs, in order, so expensive answers can be worked out on demand.
type Evidence interface {
	FolderExists() (bool, error)
	// HalfDone reports a merge, rebase, cherry-pick or similar in progress.
	HalfDone() (bool, error)
	// ChangedFiles includes untracked files.
	ChangedFiles() ([]string, error)
	// IgnoredFiles is slow in big worktrees, so it's asked last.
	IgnoredFiles() ([]string, error)
	// WorthlessIgnored reports whether an ignored path can be lost without
	// losing anything: a symlink, an empty folder, or an exact copy of the
	// main worktree's file.
	WorthlessIgnored(path string) bool
	// IgnoredBytes measures an ignored file or folder. It may stop counting
	// once it's past enough.
	IgnoredBytes(path string, enough int64) (int64, error)
	// HiddenFile names a file whose edits git was told not to report, or "".
	HiddenFile() (string, error)
	HasSubmodules() (bool, error)
	LastUsed() (time.Time, error)

	// InDefaultBranch reports whether the default branch contains HEAD.
	InDefaultBranch() (bool, error)
	// CommittedHere reports whether any commit was made in this worktree.
	CommittedHere() (bool, error)
	// UnpushedCommits counts commits on HEAD that no remote has.
	UnpushedCommits() (int, error)
	// NewerLane names another lane that has every commit on HEAD and more, or
	// "". The last lane in a chain has none.
	NewerLane() (string, error)
	// StrandedCommits counts commits this worktree has been on that no branch,
	// remote or tag has. They are lost along with a detached worktree.
	StrandedCommits() (int, error)
	// HeadStranded is the same for HEAD alone, and works without the folder.
	HeadStranded() (bool, error)

	PullRequests() ([]PullRequest, error)
	// PartOf reports whether HEAD is contained in commit. Unknown means false.
	PartOf(commit string) bool
}

// PullRequest is one opened from the worktree's branch.
type PullRequest struct {
	Number int
	State  PullRequestState
	Head   string
}

// PullRequestState is open, merged or closed without merging.
type PullRequestState string

const (
	Open   PullRequestState = "OPEN"
	Merged PullRequestState = "MERGED"
	Closed PullRequestState = "CLOSED"
)
