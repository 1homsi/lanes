package app

import (
	"errors"
	"fmt"

	"github.com/1homsi/lanes/internal/domain"
	"github.com/1homsi/lanes/internal/parallel"
)

// Scope picks which repositories to look at: one by name, everything, or
// whatever is around the folder Here.
type Scope struct {
	Repo string
	All  bool
	Here string
}

// List judges every worktree in scope.
func (s *Service) List(scope Scope) (lanes []domain.Lane, orphans []string, err error) {
	repos, orphans, err := s.reposIn(scope)
	if err != nil {
		return nil, nil, err
	}
	for _, r := range repos {
		for _, w := range r.Worktrees {
			lanes = append(lanes, domain.Lane{Repo: r, Worktree: w})
		}
	}
	at := s.moment()
	evidence := s.Worktrees.Evidence(lanes)
	parallel.Do(len(lanes), 16, func(i int) {
		lanes[i] = s.Rules.Judge(lanes[i].Repo, lanes[i].Worktree, evidence[i], at)
	})
	return lanes, orphans, nil
}

func (s *Service) reposIn(scope Scope) ([]domain.Repo, []string, error) {
	repos, orphans := s.Repos.All()
	switch {
	case scope.Repo != "":
		repos, orphans = named(repos, scope.Repo), nil
		if len(repos) == 0 {
			return nil, nil, fmt.Errorf("no repo called %q", scope.Repo)
		}
	case !scope.All:
		repos, orphans = s.nearby(repos, orphans, scope.Here)
		if len(repos) == 0 {
			return nil, nil, errors.New("no repos in this folder, try --all")
		}
	}
	return repos, orphans, nil
}

func named(repos []domain.Repo, name string) []domain.Repo {
	var found []domain.Repo
	for _, r := range repos {
		if r.Name == name {
			found = append(found, r)
		}
	}
	return found
}

// nearby keeps the repository that here belongs to, plus any below it. A repo's
// worktrees come along wherever they are on disk.
func (s *Service) nearby(repos []domain.Repo, orphans []string, here string) ([]domain.Repo, []string) {
	current, err := s.Repos.At(here)
	inRepo, listed := err == nil, false
	var near []domain.Repo
	for _, r := range repos {
		isCurrent := inRepo && r.Main == current.Main
		listed = listed || isCurrent
		if isCurrent || domain.Within(r.Main, here) {
			near = append(near, r)
		}
	}
	if inRepo && !listed {
		near = append(near, current) // outside the scan folders
	}
	var left []string
	for _, o := range orphans {
		if domain.Within(o, here) || (inRepo && domain.Within(o, current.Main)) {
			left = append(left, o)
		}
	}
	return near, left
}
