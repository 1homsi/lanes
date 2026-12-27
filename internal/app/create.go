package app

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/1homsi/lanes/internal/domain"
)

// Created describes a new lane.
type Created struct {
	Repo, Path, Start string
}

// Create makes <root>/<repo>/<name> on a branch called name. The repo is a path
// or a name; empty means the one that here is in.
func (s *Service) Create(repo, name, from, here string, noFetch bool) (Created, error) {
	r, err := s.pick(repo, here)
	if err != nil {
		return Created{}, err
	}
	path := filepath.Join(s.Root, r.Name, strings.ReplaceAll(name, "/", "-"))
	start, err := s.Worktrees.Add(r, path, name, from, noFetch)
	return Created{Repo: r.Name, Path: path, Start: start}, err
}

func (s *Service) pick(repo, here string) (domain.Repo, error) {
	if repo == "" {
		r, err := s.Repos.At(here)
		if err != nil {
			return r, errors.New("not inside a repo, so say which one: lanes new <repo> <name>")
		}
		return r, nil
	}
	if strings.ContainsRune(repo, '/') || repo == "." {
		return s.Repos.At(repo)
	}
	found := s.Repos.Named(repo)
	switch len(found) {
	case 0:
		return domain.Repo{}, fmt.Errorf("no repo called %q", repo)
	case 1:
		return found[0], nil
	}
	msg := fmt.Sprintf("%d repos are called %q, so use a path:", len(found), repo)
	for _, r := range found {
		msg += "\n  " + r.Main
	}
	return domain.Repo{}, errors.New(msg)
}
