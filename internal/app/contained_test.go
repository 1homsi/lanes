package app_test

import (
	"strings"
	"testing"

	"github.com/1homsi/lanes/internal/app"
	"github.com/1homsi/lanes/internal/domain"
)

func (w *world) laneFrom(name, from string) string {
	w.t.Helper()
	made, err := w.s.Create("app", name, from, "/", false)
	if err != nil {
		w.t.Fatal(err)
	}
	return made.Path
}

func TestOnlyTheLastLaneInAChainStays(t *testing.T) {
	w := newWorld(t)
	one := w.lane("one")
	head := w.commit(one)
	two := w.laneFrom("two", "one")
	w.want(one, domain.Unpushed, false) // the same commit isn't more
	w.commit(two)
	three := w.laneFrom("three", "two")
	w.commit(three)
	other := w.laneFrom("other", "one")
	w.commit(other)

	w.want(three, domain.Unpushed, false)
	w.want(other, domain.Unpushed, false)
	if l := w.want(two, domain.Finished, true); !strings.HasSuffix(l.Note, "newer lane three") {
		t.Errorf("note %q", l.Note)
	}
	w.want(one, domain.Finished, true)

	lanes, _, err := w.s.List(app.Scope{Repo: "app"})
	if err != nil {
		t.Fatal(err)
	}
	var ready []domain.Lane
	for _, l := range lanes {
		if l.Removable {
			ready = append(ready, l)
		}
	}
	for _, c := range w.s.Clean(ready) {
		if c.Err != nil {
			t.Error(c.Err)
		}
	}
	if exists(one) || exists(two) || !exists(three) || !exists(other) {
		t.Error("wrong lanes cleared")
	}
	if w.git(w.main, "rev-parse", "one") != head {
		t.Error("branch lost")
	}
}

func TestContainedLaneMovingOnIsKept(t *testing.T) {
	w := newWorld(t)
	one := w.lane("one")
	w.commit(one)
	w.commit(w.laneFrom("two", "one"))
	l := w.want(one, domain.Finished, true)
	w.commit(one)
	if err := w.remove(l); err == nil || !exists(one) {
		t.Fatalf("removed a lane with new work: %v", err)
	}
	w.want(one, domain.Unpushed, false)
}

func TestChainNeedsALaneWithABranchAndAFolder(t *testing.T) {
	w := newWorld(t)
	one := w.lane("one")
	w.commit(one)
	two := w.laneFrom("two", "one")
	w.commit(two)
	w.want(one, domain.Finished, true)
	w.git(two, "checkout", "-q", "--detach")
	w.want(one, domain.Unpushed, false)
	w.git(two, "checkout", "-q", "two")
	w.git(w.main, "worktree", "remove", two)
	w.want(one, domain.Unpushed, false)
}
