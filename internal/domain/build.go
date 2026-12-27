package domain

import "time"

// Build is a build folder inside a checkout: a worktree or the main one.
type Build struct {
	Repo     Repo
	Checkout string // the working tree it belongs to
	Path     string
	SizeKB   int64    // what clearing it would free
	Keep     []string // finished apps inside, which stay
	LastUsed time.Time
	Busy     bool // a build is running, or a program inside is
}

// JudgeBuild says whether a build folder may be cleared, and why. Losing one
// costs a rebuild and never any work, so the state of its lane doesn't matter.
func (r Rules) JudgeBuild(b Build, at Moment) (clear bool, note string) {
	if b.Busy {
		return false, "in use right now"
	}
	if at.Running == nil {
		return false, "can't tell which programs are running"
	}
	for _, path := range at.Running {
		if Within(path, b.Path) {
			return false, "a program is running inside"
		}
	}
	idle := at.Now.Sub(b.LastUsed)
	note = "last used " + ago(idle) + " ago"
	if len(b.Keep) > 0 {
		note += ", keeps the finished " + Count(len(b.Keep), "app folder")
	}
	return b.SizeKB > 0 && idle >= r.BuildAfter, note
}
