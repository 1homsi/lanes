package app

import (
	"errors"
	"fmt"
	"sort"

	"github.com/1homsi/lanes/internal/domain"
	"github.com/1homsi/lanes/internal/parallel"
)

// Builds finds and clears build folders.
type Builds interface {
	// In lists the build folders of one checkout. Git must ignore them.
	In(checkout string) ([]string, error)
	// Read measures one. It fails if the folder isn't clearly a build folder.
	Read(path string) (domain.Build, error)
	// Clear deletes one except for what must be kept. It fails if a build is
	// running there.
	Clear(domain.Build) error
}

// Builds splits the build folders in scope into idle ones and the rest, biggest
// first. Failed holds one error per place that couldn't be checked.
func (s *Service) Builds(scope Scope) (idle, kept []domain.Build, failed []error, err error) {
	repos, _, err := s.reposIn(scope)
	if err != nil {
		return nil, nil, nil, err
	}
	var found []domain.Build
	for _, r := range repos {
		found = append(found, domain.Build{Repo: r, Checkout: r.Main})
		for _, w := range r.Worktrees {
			found = append(found, domain.Build{Repo: r, Checkout: w.Path})
		}
	}
	paths, errs := make([][]string, len(found)), make([]error, len(found))
	parallel.Do(len(found), 8, func(i int) { paths[i], errs[i] = s.BuildFolders.In(found[i].Checkout) })
	var builds []domain.Build
	for i, c := range found {
		if errs[i] != nil {
			failed = append(failed, fmt.Errorf("%s: %w", c.Checkout, errs[i]))
		}
		for _, p := range paths[i] {
			builds = append(builds, domain.Build{Repo: c.Repo, Checkout: c.Checkout, Path: p})
		}
	}
	if len(builds) == 0 {
		return nil, nil, failed, nil
	}
	momentCh := make(chan domain.Moment, 1)
	go func() { momentCh <- s.moment() }()
	errs = make([]error, len(builds))
	parallel.Do(len(builds), 6, func(i int) { builds[i], errs[i] = s.readBuild(builds[i]) })
	at := <-momentCh
	for i, b := range builds {
		if errs[i] != nil {
			failed = append(failed, fmt.Errorf("%s: %w", b.Path, errs[i]))
		} else if clear, _ := s.Rules.JudgeBuild(b, at); clear {
			idle = append(idle, b)
		} else if b.SizeKB > 0 {
			kept = append(kept, b)
		}
	}
	for _, list := range [][]domain.Build{idle, kept} {
		sort.SliceStable(list, func(i, j int) bool { return list[i].SizeKB > list[j].SizeKB })
	}
	return idle, kept, failed, nil
}

func (s *Service) readBuild(b domain.Build) (domain.Build, error) {
	read, err := s.BuildFolders.Read(b.Path)
	if err != nil {
		return b, err
	}
	read.Repo, read.Checkout, read.Path = b.Repo, b.Checkout, b.Path
	return read, nil
}

// ClearBuilds returns one error per build, nil where it worked. Like Clean, it
// judges each one again first.
func (s *Service) ClearBuilds(builds []domain.Build) []error {
	at := s.moment()
	errs := make([]error, len(builds))
	parallel.Do(len(builds), 4, func(i int) { errs[i] = s.clearBuild(builds[i], at) })
	return errs
}

func (s *Service) clearBuild(b domain.Build, at domain.Moment) error {
	again, err := s.readBuild(b)
	if err != nil {
		return err
	}
	if clear, note := s.Rules.JudgeBuild(again, at); !clear {
		return errors.New("changed since it was listed: " + note)
	}
	return s.BuildFolders.Clear(again)
}
