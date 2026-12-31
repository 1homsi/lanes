package domain

import (
	"errors"
	"strings"
	"testing"
	"time"
)

var now = time.Date(2026, 1, 31, 12, 0, 0, 0, time.UTC)

// fake is evidence for a merged, clean, long untouched worktree, which is the
// one kind that may go. Each test spoils one thing about it.
type fake struct {
	missing, halfDone, submodules, unmerged, noCommits, headStranded, partOf bool

	changed            []string
	ignored            []string
	worthless          map[string]bool
	sizes              map[string]int64
	hidden             string
	used               time.Time
	unpushed, stranded int
	prs                []PullRequest
	newer              string
	fail               string // name of the question that errors
}

func (f *fake) err(q string) error {
	if f.fail == q {
		return errors.New("boom\ndetails")
	}
	return nil
}
func (f *fake) FolderExists() (bool, error)       { return !f.missing, f.err("folder") }
func (f *fake) HalfDone() (bool, error)           { return f.halfDone, f.err("halfdone") }
func (f *fake) ChangedFiles() ([]string, error)   { return f.changed, f.err("changed") }
func (f *fake) IgnoredFiles() ([]string, error)   { return f.ignored, f.err("ignored") }
func (f *fake) WorthlessIgnored(path string) bool { return f.worthless[path] }
func (f *fake) IgnoredBytes(p string, _ int64) (int64, error) {
	return f.sizes[p], f.err("size")
}
func (f *fake) HiddenFile() (string, error)          { return f.hidden, f.err("hidden") }
func (f *fake) HasSubmodules() (bool, error)         { return f.submodules, f.err("submodules") }
func (f *fake) LastUsed() (time.Time, error)         { return f.used, f.err("used") }
func (f *fake) InDefaultBranch() (bool, error)       { return !f.unmerged, f.err("merged") }
func (f *fake) CommittedHere() (bool, error)         { return !f.noCommits, f.err("history") }
func (f *fake) UnpushedCommits() (int, error)        { return f.unpushed, f.err("unpushed") }
func (f *fake) NewerLane() (string, error)           { return f.newer, f.err("newer") }
func (f *fake) StrandedCommits() (int, error)        { return f.stranded, f.err("stranded") }
func (f *fake) HeadStranded() (bool, error)          { return f.headStranded, f.err("head") }
func (f *fake) PullRequests() ([]PullRequest, error) { return f.prs, f.err("prs") }
func (f *fake) PartOf(string) bool                   { return f.partOf }

func TestJudge(t *testing.T) {
	type in struct {
		ev *fake
		w  *Worktree
		r  *Repo
		at *Moment
	}
	detached := func(x in) { x.w.Branch = "" }
	cases := []struct {
		name      string
		spoil     func(in)
		state     State
		removable bool
	}{
		{"merged", func(in) {}, Finished, true},
		{"merged, detached", detached, Finished, true},
		{"locked", func(x in) { x.w.Locked = true }, InUse, false},
		{"locked and missing", func(x in) { x.w.Locked, x.ev.missing = true, true }, InUse, false},
		{"program inside", func(x in) { x.at.Running = []string{"/w/x/src"} }, InUse, false},
		{"program next door", func(x in) { x.at.Running = []string{"/w/xy"} }, Finished, true},
		{"processes unknown", func(x in) { x.at.Running = nil }, Unsure, false},
		{"worktree inside", func(x in) { x.r.Worktrees = []Worktree{{Path: "/w/x"}, {Path: "/w/x/y"}} }, InUse, false},
		{"half-done rebase", func(x in) { x.ev.halfDone = true }, Dirty, false},
		{"changed file", func(x in) { x.ev.changed = []string{"a"} }, Dirty, false},
		{"hidden edit", func(x in) { x.ev.hidden = "a" }, Unsure, false},
		{"submodules", func(x in) { x.ev.submodules = true }, Unsure, false},
		{"ignored .env", func(x in) { x.ev.ignored = []string{".env"} }, Leftover, false},
		{"ignored copy", func(x in) { x.ev.ignored, x.ev.worthless = []string{".env"}, map[string]bool{".env": true} }, Finished, true},
		{"ignored build output", func(x in) { x.ev.ignored = []string{"web/node_modules/"} }, Finished, true},
		{"used an hour ago", func(x in) { x.ev.used = now.Add(-time.Hour) }, Finished, false},
		{"used in the future", func(x in) { x.ev.used = now.Add(time.Hour) }, Finished, false},
		{"new", func(x in) { x.ev.noCommits, x.ev.used = true, now.Add(-24*time.Hour) }, Empty, false},
		{"abandoned", func(x in) { x.ev.noCommits = true }, Empty, true},
		{"abandoned with .env", func(x in) { x.ev.noCommits, x.ev.ignored = true, []string{".env"} }, Leftover, false},
		{"detached, commits left behind", func(x in) { detached(x); x.ev.stranded = 1 }, Unpushed, false},

		{"missing", func(x in) { x.ev.missing = true }, Gone, true},
		{"missing drive", func(x in) { x.ev.missing, x.w.Path = true, "/Volumes/usb/x" }, Gone, false},
		{"missing, detached", func(x in) { detached(x); x.ev.missing = true }, Gone, true},
		{"missing, detached, only copy", func(x in) { detached(x); x.ev.missing, x.ev.headStranded = true, true }, Gone, false},
		{"missing, detached, unknown", func(x in) { detached(x); x.ev.missing, x.ev.fail = true, "head" }, Gone, false},

		{"unpushed", func(x in) { x.ev.unmerged, x.ev.unpushed = true, 2 }, Unpushed, false},
		{"pushed", func(x in) { x.ev.unmerged = true }, Pushed, false},
		{"pushed, detached", func(x in) { detached(x); x.ev.unmerged = true }, Pushed, false},
		{"GitHub down", func(x in) { x.ev.unmerged, x.ev.fail = true, "prs" }, Pushed, false},
		{"open PR", func(x in) { x.ev.unmerged, x.ev.prs = true, []PullRequest{{2, Merged, "h"}, {3, Open, "h"}} }, Review, false},
		{"closed PR", func(x in) { x.ev.unmerged, x.ev.prs = true, []PullRequest{{1, Closed, "h"}} }, Pushed, false},
		{"squash merged", func(x in) { x.ev.unmerged, x.ev.unpushed, x.ev.prs = true, 1, []PullRequest{{1, Merged, "h"}} }, Finished, true},
		{"merged with more on top", func(x in) { x.ev.unmerged, x.ev.partOf, x.ev.prs = true, true, []PullRequest{{1, Merged, "z"}} }, Finished, true},
		{"merged, then changed here", func(x in) { x.ev.unmerged, x.ev.unpushed, x.ev.prs = true, 1, []PullRequest{{1, Merged, "z"}} }, Unpushed, false},

		{"in a newer lane", func(x in) { x.ev.unmerged, x.ev.unpushed, x.ev.newer = true, 2, "y" }, Finished, true},
		{"in a newer lane, detached", func(x in) { detached(x); x.ev.unmerged, x.ev.newer = true, "y" }, Finished, true},
		{"in a newer lane, detached, commits left behind", func(x in) { detached(x); x.ev.unmerged, x.ev.newer, x.ev.stranded = true, "y", 1 }, Unpushed, false},
		{"in a newer lane, used lately", func(x in) { x.ev.unmerged, x.ev.newer, x.ev.used = true, "y", now.Add(-time.Hour) }, Finished, false},
		{"in a newer lane, changed file", func(x in) { x.ev.unmerged, x.ev.newer, x.ev.changed = true, "y", []string{"a"} }, Dirty, false},
		{"in a newer lane, nothing committed", func(x in) {
			x.ev.unmerged, x.ev.newer, x.ev.noCommits, x.ev.used = true, "y", true, now.Add(-24*time.Hour)
		}, Empty, false},
		{"in a newer lane, open PR", func(x in) { x.ev.unmerged, x.ev.newer, x.ev.prs = true, "y", []PullRequest{{1, Open, "h"}} }, Review, false},
		{"in a newer lane, closed PR", func(x in) { x.ev.unmerged, x.ev.newer, x.ev.prs = true, "y", []PullRequest{{1, Closed, "h"}} }, Finished, true},
		{"in a newer lane, GitHub down", func(x in) { x.ev.unmerged, x.ev.newer, x.ev.fail = true, "y", "prs" }, Pushed, false},
		{"newer lanes unknown", func(x in) { x.ev.unmerged, x.ev.fail = true, "newer" }, Unsure, false},
	}
	for _, q := range []string{"folder", "halfdone", "changed", "ignored", "hidden", "submodules", "merged", "history", "used"} {
		cases = append(cases, struct {
			name      string
			spoil     func(in)
			state     State
			removable bool
		}{q + " check fails", func(x in) { x.ev.fail = q }, Unsure, false})
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			x := in{
				ev: &fake{used: now.Add(-30 * 24 * time.Hour)},
				w:  &Worktree{Path: "/w/x", Head: "h", Branch: "x"},
				r:  &Repo{Name: "app", Main: "/app"},
				at: &Moment{Now: now, Running: []string{"/"}},
			}
			c.spoil(x)
			rules := Rules{Quiet: 2 * time.Hour, EmptyAfter: 72 * time.Hour}
			got := rules.Judge(*x.r, *x.w, x.ev, *x.at)
			if got.State != c.state || got.Removable != c.removable {
				t.Errorf("got %s removable=%v (%s), want %s removable=%v", got.State, got.Removable, got.Note, c.state, c.removable)
			}
			if got.Note == "" || strings.Contains(got.Note, "\n") {
				t.Errorf("bad note %q", got.Note)
			}
		})
	}
}

func TestIgnoredFilesAreCopiedUpToALimit(t *testing.T) {
	judge := func(limit int64, ev *fake) Lane {
		ev.used = now.Add(-30 * 24 * time.Hour)
		return Rules{SaveUpTo: limit}.Judge(Repo{Main: "/app"}, Worktree{Path: "/w/x", Branch: "x"}, ev, Moment{Now: now, Running: []string{"/"}})
	}
	ignored := []string{".env", "data/", "node_modules/"}
	sizes := map[string]int64{".env": 1, "data/": 99}
	if l := judge(100, &fake{ignored: ignored, sizes: sizes}); !l.Removable || strings.Join(l.Ignored, " ") != ".env data/" {
		t.Errorf("at the limit: %+v", l)
	}
	if l := judge(99, &fake{ignored: ignored, sizes: sizes}); l.Removable || l.State != Leftover || !strings.HasSuffix(l.Note, "data/, .env") {
		t.Errorf("over the limit, biggest first: %+v", l)
	}
	if l := judge(0, &fake{ignored: ignored, sizes: sizes}); l.Removable || l.State != Leftover {
		t.Errorf("copying turned off: %+v", l)
	}
	if l := judge(100, &fake{ignored: ignored, sizes: sizes, fail: "size"}); l.Removable || l.State != Unsure {
		t.Errorf("size unknown: %+v", l)
	}
}

func TestDisposable(t *testing.T) {
	r := Rules{Disposable: []string{"api/gen", ""}}
	for p, want := range map[string]bool{
		"api/gen/": true, "api/gen/x.go": true, "web/api/gen/": false, "api/general/": false,
		"a/node_modules/": true, "my_node_modules/": false, "x.log": true, ".env": false,
	} {
		if got := r.disposable(p); got != want {
			t.Errorf("%s: got %v", p, got)
		}
	}
}

func TestKeepsakesSkipsWorthlessForDisposable(t *testing.T) {
	r := Rules{Disposable: []string{"gen"}}
	var checked []string
	keep := r.keepsakes([]string{"node_modules/", "gen/a.go", "debug.log", ".env"}, func(p string) bool {
		checked = append(checked, p)
		return false
	})
	if len(checked) != 1 || checked[0] != ".env" {
		t.Fatalf("worthless checked %v, want [.env]", checked)
	}
	if len(keep) != 1 || keep[0] != ".env" {
		t.Fatalf("keepsakes = %v, want [.env]", keep)
	}
}
