package app

import (
	"errors"
	"fmt"
	"path/filepath"

	"github.com/1homsi/lanes/internal/domain"
	"github.com/1homsi/lanes/internal/parallel"
)

// Cleared is what became of one lane. Copy is the folder its ignored files were
// copied to, if it had any worth keeping. A copy can outlive a failed removal.
type Cleared struct {
	Copy string
	Err  error
}

// Clean removes lanes and says how each one went.
// Minutes may have passed since they were listed, so each is judged again from
// scratch with new evidence.
func (s *Service) Clean(lanes []domain.Lane) []Cleared {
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

	done := make([]Cleared, len(lanes))
	fresh := make([]domain.Lane, len(lanes))
	for i, l := range lanes {
		idx := seen[l.Repo.Main]
		fresh[i], done[i].Err = matchWorktree(l, repos[idx], repoErrs[idx])
	}
	evidence := s.Worktrees.Evidence(fresh)
	at := <-momentCh
	parallel.Do(len(lanes), 4, func(i int) {
		if done[i].Err == nil {
			done[i] = s.remove(fresh[i], evidence[i], at)
		}
	})
	return done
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

func (s *Service) remove(l domain.Lane, ev domain.Evidence, at domain.Moment) (done Cleared) {
	again := s.Rules.Judge(l.Repo, l.Worktree, ev, at)
	if !again.Removable {
		done.Err = fmt.Errorf("changed since it was listed: %s", again.Note)
		return done
	}
	if again.State != domain.Gone && len(again.Ignored) > 0 {
		if done.Copy, done.Err = s.Copies.Save(again, again.Ignored, at.Now); done.Err != nil {
			done.Err = fmt.Errorf("couldn't copy its ignored files: %w", done.Err)
			return done
		}
	}
	if done.Err = s.Worktrees.Remove(l.Repo, l.Worktree); done.Err != nil {
		return done
	}
	if parent := filepath.Dir(l.Worktree.Path); filepath.Dir(parent) == s.Root {
		s.Machine.RemoveIfEmpty(parent)
	}
	return done
}

// DropOldCopies deletes copies of ignored files that have been kept long enough.
func (s *Service) DropOldCopies() error {
	return s.Copies.DropBefore(s.Now().Add(-s.Rules.SaveFor))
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
