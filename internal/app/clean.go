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
	at := s.moment()
	errs := make([]error, len(lanes))
	fresh := make([]domain.Lane, len(lanes))
	parallel.Do(len(lanes), 8, func(i int) { fresh[i], errs[i] = s.reread(lanes[i]) })
	evidence := s.Worktrees.Evidence(fresh)
	parallel.Do(len(lanes), 4, func(i int) {
		if errs[i] == nil {
			errs[i] = s.remove(fresh[i], evidence[i], at)
		}
	})
	return errs
}

func (s *Service) reread(l domain.Lane) (domain.Lane, error) {
	repo, err := s.Repos.At(l.Repo.Main)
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
