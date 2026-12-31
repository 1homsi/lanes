package domain

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"
)

// Rules are the user's choices about what may be removed.
type Rules struct {
	// Quiet is how long a finished lane must sit untouched first.
	Quiet time.Duration
	// EmptyAfter is the same, for lanes where nothing was ever committed.
	EmptyAfter time.Duration
	// BuildAfter is the same, for build folders.
	BuildAfter time.Duration
	// Disposable lists ignored paths that are safe to lose, on top of the
	// built-in ones. "gen" matches a folder of that name anywhere; "a/b"
	// matches that path from the top of the worktree.
	Disposable []string
	// SaveUpTo is how many bytes of other ignored files may be copied aside so
	// a finished lane can go. Lanes with more stay. Zero never copies.
	SaveUpTo int64
	// SaveFor is how long those copies last.
	SaveFor time.Duration
}

// Moment is what was true of the whole machine when judging.
type Moment struct {
	Now time.Time
	// Running lists the folders and files running programs were started in and
	// from; nil if unknown.
	Running []string
}

// Judge decides what state a worktree is in. Checks run from "someone is using
// this" to "this is done", and the first one that applies wins.
func (r Rules) Judge(repo Repo, w Worktree, ev Evidence, at Moment) Lane {
	c := &hearing{rules: r, ev: ev, at: at, lane: Lane{Repo: repo, Worktree: w}}
	for _, check := range []func() bool{c.gone, c.inUse, c.unsaved, c.done, c.reviewed, c.contained} {
		if check() {
			return c.lane
		}
	}
	c.unfinished("")
	return c.lane
}

// hearing is one judgement in progress. Each check returns true once it has
// reached a verdict.
type hearing struct {
	rules Rules
	ev    Evidence
	at    Moment
	lane  Lane
}

func (c *hearing) verdict(s State, format string, args ...any) bool {
	c.lane.State, c.lane.Note = s, fmt.Sprintf(format, args...)
	return true
}

func (c *hearing) unsure(what string, err error) bool {
	msg, _, _ := strings.Cut(err.Error(), "\n")
	return c.verdict(Unsure, "couldn't check %s: %s", what, msg)
}

// gone handles a worktree whose folder has disappeared. Dropping git's record
// also drops a detached HEAD, so its commit must be reachable some other way.
func (c *hearing) gone() bool {
	w := c.lane.Worktree
	if w.Locked {
		return c.verdict(InUse, "locked")
	}
	there, err := c.ev.FolderExists()
	if err != nil {
		return c.unsure("the folder", err)
	}
	if there {
		return false
	}
	if strings.HasPrefix(w.Path, "/Volumes/") {
		return c.verdict(Gone, "on a drive that isn't connected")
	}
	if w.Branch == "" {
		if stranded, err := c.ev.HeadStranded(); err != nil || stranded {
			return c.verdict(Gone, "folder no longer exists, but its commits are on no branch")
		}
	}
	c.lane.Removable = true
	return c.verdict(Gone, "folder no longer exists")
}

func (c *hearing) inUse() bool {
	path := c.lane.Worktree.Path
	if c.at.Running == nil {
		return c.verdict(Unsure, "couldn't tell whether anything is running here")
	}
	for _, dir := range c.at.Running {
		if Within(dir, path) {
			return c.verdict(InUse, "a program is running here")
		}
	}
	for _, other := range c.lane.Repo.Worktrees {
		if other.Path != path && Within(other.Path, path) {
			return c.verdict(InUse, "another worktree lives inside it")
		}
	}
	return false
}

func (c *hearing) unsaved() bool {
	if busy, err := c.ev.HalfDone(); err != nil {
		return c.unsure("git", err)
	} else if busy {
		return c.verdict(Dirty, "a merge, rebase or similar is half done")
	}
	changed, err := c.ev.ChangedFiles()
	if err != nil {
		return c.unsure("for changes", err)
	}
	if n := len(changed); n > 0 {
		return c.verdict(Dirty, "%s", Count(n, "unsaved file"))
	}
	if hidden, err := c.ev.HiddenFile(); err != nil {
		return c.unsure("for hidden changes", err)
	} else if hidden != "" {
		return c.verdict(Unsure, "git is told not to report changes to %s", hidden)
	}
	if subs, err := c.ev.HasSubmodules(); err != nil {
		return c.unsure("for submodules", err)
	} else if subs {
		return c.verdict(Unsure, "has submodules, remove it by hand")
	}
	return false
}

// done covers worktrees whose HEAD the default branch already has. A brand new
// lane looks exactly like a merged one there; only its own history differs.
func (c *hearing) done() bool {
	merged, err := c.ev.InDefaultBranch()
	if err != nil {
		return c.unsure("whether it's merged", err)
	}
	if !merged {
		return false
	}
	return c.landed("merged")
}

// contained covers worktrees whose commits all live on in a newer lane, as when
// each step of some work gets a lane of its own.
func (c *hearing) contained() bool {
	newer, err := c.ev.NewerLane()
	if err != nil {
		return c.unsure("for newer lanes", err)
	}
	return newer != "" && c.landed("all in newer lane "+newer)
}

// landed handles a worktree whose HEAD is safe somewhere else.
func (c *hearing) landed(note string) bool {
	worked, err := c.ev.CommittedHere()
	if err != nil {
		return c.unsure("its history", err)
	}
	if !worked {
		return c.clear(Empty, "nothing committed", c.rules.EmptyAfter)
	}
	if c.lane.Worktree.Branch == "" {
		if n, err := c.ev.StrandedCommits(); err != nil {
			return c.unsure("its history", err)
		} else if n > 0 {
			return c.verdict(Unpushed, "%s on no branch", Count(n, "commit"))
		}
	}
	return c.clear(Finished, note, c.rules.Quiet)
}

func (c *hearing) reviewed() bool {
	if c.lane.Worktree.Branch == "" {
		return false
	}
	prs, err := c.ev.PullRequests()
	if err != nil {
		return c.unfinished(" (couldn't check GitHub)")
	}
	for _, pr := range prs {
		if pr.State == Open {
			return c.verdict(Review, "in review #%d", pr.Number)
		}
	}
	note := ""
	for _, pr := range prs {
		switch pr.State {
		case Merged:
			// A squash merge leaves no trace in git, so compare with the
			// commit that was merged.
			if pr.Head == c.lane.Worktree.Head || c.ev.PartOf(pr.Head) {
				return c.clear(Finished, fmt.Sprintf("merged in #%d", pr.Number), c.rules.Quiet)
			}
			note = fmt.Sprintf(", #%d was merged but this copy differs", pr.Number)
		case Closed:
			if note == "" {
				note = fmt.Sprintf(", #%d was closed", pr.Number)
			}
		}
	}
	return c.contained() || c.unfinished(note)
}

func (c *hearing) unfinished(note string) bool {
	n, err := c.ev.UnpushedCommits()
	if err != nil {
		return c.unsure("for unpushed commits", err)
	}
	if n > 0 {
		return c.verdict(Unpushed, "%s not on any remote%s", Count(n, "commit"), note)
	}
	return c.verdict(Pushed, "pushed, not merged%s", note)
}

// clear is the only way a lane that still has a folder becomes removable.
func (c *hearing) clear(s State, note string, quiet time.Duration) bool {
	ignored, err := c.ev.IgnoredFiles()
	if err != nil {
		return c.unsure("for ignored files", err)
	}
	c.lane.Ignored = c.rules.keepsakes(ignored, c.ev.WorthlessIgnored)
	if big, err := c.tooBigToSave(c.lane.Ignored); err != nil {
		return c.unsure("the size of ignored files", err)
	} else if len(big) > 0 {
		return c.verdict(Leftover, "%s, but has ignored files: %s", note, SomeOf(big))
	}
	used, err := c.ev.LastUsed()
	if err != nil {
		return c.unsure("when it was last used", err)
	}
	if idle := c.at.Now.Sub(used); idle < quiet {
		return c.verdict(s, "%s, used %s ago, so leaving it for now", note, ago(idle))
	}
	c.lane.Removable = true
	if len(c.lane.Ignored) > 0 {
		note += ", will keep a copy of " + SomeOf(c.lane.Ignored)
	}
	return c.verdict(s, "%s", note)
}

// tooBigToSave returns the paths, biggest first, if together they're more than
// may be copied aside, and nothing if they fit.
func (c *hearing) tooBigToSave(paths []string) ([]string, error) {
	limit := c.rules.SaveUpTo
	if limit <= 0 {
		return paths, nil
	}
	var total int64
	sizes := make(map[string]int64, len(paths))
	for _, p := range paths {
		size, err := c.ev.IgnoredBytes(p, limit)
		if err != nil {
			return nil, err
		}
		sizes[p] = size
		total += size
	}
	if total <= limit {
		return nil, nil
	}
	big := slices.Clone(paths)
	slices.SortStableFunc(big, func(a, b string) int { return cmp.Compare(sizes[b], sizes[a]) })
	return big, nil
}
