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
	s.judge(lanes)
	return lanes, orphans, nil
}

// judge fills in the verdict on each lane.
func (s *Service) judge(lanes []domain.Lane) {
	if len(lanes) == 0 {
		return
	}
	// Run process scanning concurrently with main-repo metadata and GitHub
	// lookups, but wait for it to finish before any git command runs inside a
	// worktree so lsof cannot observe our own git subprocesses.
	momentCh := make(chan domain.Moment, 1)
	go func() { momentCh <- s.moment() }()
	evidence := s.Worktrees.Evidence(lanes)
	at := <-momentCh
	parallel.Do(len(lanes), 16, func(i int) {
		lanes[i] = s.Rules.Judge(lanes[i].Repo, lanes[i].Worktree, evidence[i], at)
	})
}

func (s *Service) reposIn(scope Scope) ([]domain.Repo, []string, error) {
	switch {
	case scope.All:
		repos, orphans := s.Repos.All()
		return repos, orphans, nil
	case scope.Repo != "":
		repos := s.Repos.Named(scope.Repo)
		if len(repos) == 0 {
			return nil, nil, fmt.Errorf("no repo called %q", scope.Repo)
		}
		return repos, nil, nil
	default:
		repos, orphans := s.Repos.Under(scope.Here)
		if len(repos) == 0 {
			return nil, nil, errors.New("no repos in this folder, try --all")
		}
		return repos, orphans, nil
	}
}
