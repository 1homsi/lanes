package app

import (
	"errors"
	"fmt"
	"path/filepath"

	"github.com/1homsi/lanes/internal/domain"
	"github.com/1homsi/lanes/internal/parallel"
)

// Clean removes lanes and returns one error per lane, nil where it worked.
func (s *Service) Clean(lanes []domain.Lane) []error {
	at := s.moment()
	errs := make([]error, len(lanes))
	parallel.Do(len(lanes), 4, func(i int) { errs[i] = s.remove(lanes[i], at) })
	return errs
}

// remove judges the lane again from scratch, since minutes may have passed
// since it was listed.
func (s *Service) remove(l domain.Lane, at domain.Moment) error {
	repo, err := s.Repos.At(l.Repo.Main)
	if err != nil {
		return err
	}
	for _, w := range repo.Worktrees {
		if w.Path != l.Worktree.Path {
			continue
		}
		again := s.Rules.Judge(repo, w, s.Worktrees.Evidence(repo, w), at)
		if !again.Removable || w.Head != l.Worktree.Head {
			return fmt.Errorf("changed since it was listed: %s", again.Note)
		}
		if err := s.Worktrees.Remove(repo, w); err != nil {
			return err
		}
		if parent := filepath.Dir(w.Path); filepath.Dir(parent) == s.Root {
			s.Machine.RemoveIfEmpty(parent)
		}
		return nil
	}
	return errors.New("git no longer lists it")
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
