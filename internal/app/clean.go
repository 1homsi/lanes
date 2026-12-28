package app

import (
	"errors"
	"fmt"
	"path/filepath"

	"github.com/1homsi/lanes/internal/domain"
	"github.com/1homsi/lanes/internal/parallel"
)

// Clean removes lanes and returns one error per lane, nil where it worked.
// Minutes may have passed since they were listed, so each is judged again from
// scratch with new evidence.
func (s *Service) Clean(lanes []domain.Lane) []error {
	if len(lanes) == 0 {
		return nil
	}
	momentCh := make(chan domain.Moment, 1)
	go func() { momentCh <- s.moment() }()

	// Reread each unique repository once rather than once per lane.
	var mains []string
	seen := make(map[string]int)
	for _, l := range lanes {
		if _, ok := seen[l.Repo.Main]; !ok {
			seen[l.Repo.Main] = len(mains)
			mains = append(mains, l.Repo.Main)
		}
	}
	repos := make([]domain.Repo, len(mains))
	repoErrs := make([]error, len(mains))
	parallel.Do(len(mains), 8, func(i int) { repos[i], repoErrs[i] = s.Repos.At(mains[i]) })

	errs := make([]error, len(lanes))
	fresh := make([]domain.Lane, len(lanes))
	for i, l := range lanes {
		idx := seen[l.Repo.Main]
		fresh[i], errs[i] = matchWorktree(l, repos[idx], repoErrs[idx])
	}
	evidence := s.Worktrees.Evidence(fresh)
	at := <-momentCh
	parallel.Do(len(lanes), 4, func(i int) {
		if errs[i] == nil {
			errs[i] = s.remove(fresh[i], evidence[i], at)
		}
	})
	return errs
}

func matchWorktree(l domain.Lane, repo domain.Repo, err error) (domain.Lane, error) {
	if err != nil {
		return l, err
	}
	for _, w := range repo.Worktrees {
		if w.Path != l.Worktree.Path {
			continue
		}
		if w.Head != l.Worktree.Head || w.Branch != l.Worktree.Branch {
			return l, errors.New("changed since it was listed")
		}
		return domain.Lane{Repo: repo, Worktree: w}, nil
	}
	return l, errors.New("git no longer lists it")
}

func (s *Service) remove(l domain.Lane, ev domain.Evidence, at domain.Moment) error {
	again := s.Rules.Judge(l.Repo, l.Worktree, ev, at)
	if !again.Removable {
		return fmt.Errorf("changed since it was listed: %s", again.Note)
	}
	if err := s.Worktrees.Remove(l.Repo, l.Worktree); err != nil {
		return err
	}
	if parent := filepath.Dir(l.Worktree.Path); filepath.Dir(parent) == s.Root {
		s.Machine.RemoveIfEmpty(parent)
	}
	return nil
}

// Measure returns the disk use of each lane in KB.
func (s *Service) Measure(lanes []domain.Lane) []int64 {
	sizes := make([]int64, len(lanes))
	parallel.Do(len(lanes), 6, func(i int) {
		if lanes[i].State != domain.Gone {
			sizes[i] = s.Machine.DiskUseKB(lanes[i].Worktree.Path)
		}
	})
	return sizes
}
