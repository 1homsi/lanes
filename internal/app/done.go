package app

import (
	"errors"
	"fmt"
	"path/filepath"

	"github.com/1homsi/lanes/internal/domain"
)

// Done clears one lane by name. Whoever names a lane says they're finished with
// it, so it needn't sit untouched first. Every other rule still holds.
func (s *Service) Done(repo, name, here string) (domain.Lane, Cleared, error) {
	l, err := s.find(repo, name, here)
	if err != nil {
		return l, Cleared{}, err
	}
	if domain.Within(here, l.Worktree.Path) {
		return l, Cleared{}, fmt.Errorf("you're inside it, so leave first: cd %s", l.Repo.Main)
	}
	now := *s
	now.Rules.Quiet, now.Rules.EmptyAfter = 0, 0
	one := []domain.Lane{l}
	now.judge(one)
	if st := one[0].State; st == domain.Pushed || st == domain.Unpushed {
		// It may have been merged since anyone last fetched. If fetching
		// fails, the first verdict stands.
		if s.Worktrees.Refresh(l.Repo) == nil {
			now.judge(one)
		}
	}
	if !one[0].Removable {
		return one[0], Cleared{}, errors.New(one[0].Note)
	}
	done := now.Clean(one)[0]
	return one[0], done, done.Err
}

// find looks a lane up by branch, folder name or full path.
func (s *Service) find(repo, name, here string) (domain.Lane, error) {
	path := ""
	if filepath.IsAbs(name) {
		path = filepath.Clean(name)
		if real, err := filepath.EvalSymlinks(path); err == nil {
			path = real
		}
		if _, err := s.Repos.At(path); err == nil && repo == "" {
			here = path
		}
	}
	r, err := s.pick(repo, here)
	if err != nil {
		return domain.Lane{}, err
	}
	var found []domain.Worktree
	for _, w := range r.Worktrees {
		if w.Path == path || w.Branch == name || filepath.Base(w.Path) == name {
			found = append(found, w)
		}
	}
	switch len(found) {
	case 0:
		return domain.Lane{}, fmt.Errorf("%s has no lane called %q", r.Name, name)
	case 1:
		return domain.Lane{Repo: r, Worktree: found[0]}, nil
	}
	msg := fmt.Sprintf("%d lanes match %q, so use a path:", len(found), name)
	for _, w := range found {
		msg += "\n  " + w.Path
	}
	return domain.Lane{}, errors.New(msg)
}
