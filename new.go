package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// newLane creates <root>/<repo>/<name> on a branch called name. An existing
// branch is reused; otherwise it starts from the remote's default branch.
func newLane(c Config, repo Repo, name, from string) (path, start string, err error) {
	if _, err := git(repo.Main, "check-ref-format", "--branch", name); err != nil {
		return "", "", fmt.Errorf("%q can't be used as a branch name", name)
	}
	path = filepath.Join(c.Root, repo.Name, strings.ReplaceAll(name, "/", "-"))
	if exists(path) {
		return "", "", fmt.Errorf("%s already exists", path)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", "", err
	}
	if _, err := git(repo.Main, "rev-parse", "-q", "--verify", "refs/heads/"+name); err == nil {
		if from != "" {
			return "", "", fmt.Errorf("branch %s already exists, so --from can't apply", name)
		}
		_, err = run(10*time.Minute, repo.Main, "git", "worktree", "add", path, name)
		return path, "existing branch " + name, err
	}
	if from == "" {
		if _, err := git(repo.Main, "remote", "get-url", "origin"); err == nil {
			if _, err := run(2*time.Minute, repo.Main, "git", "fetch", "-q", "origin"); err != nil {
				fmt.Fprintln(os.Stderr, "couldn't fetch, starting from what's already here")
			}
		}
		if from = defaultBranch(repo.Main); from == "" {
			from = "HEAD"
		}
	}
	_, err = run(10*time.Minute, repo.Main, "git", "worktree", "add", "--no-track", "-b", name, path, from)
	return path, strings.TrimPrefix(from, "refs/remotes/"), err
}

// pickRepo resolves a repo given by path or by name; "" means the current one.
func pickRepo(c Config, arg string) (Repo, error) {
	if arg == "" {
		r, err := readRepo(".")
		if err != nil {
			return r, errors.New("not inside a repo, so say which one: lanes new <repo> <name>")
		}
		return r, nil
	}
	if strings.ContainsRune(arg, '/') || arg == "." {
		return readRepo(arg)
	}
	repos, _ := findRepos(c)
	var found []Repo
	for _, r := range repos {
		if r.Name == arg {
			found = append(found, r)
		}
	}
	switch len(found) {
	case 0:
		return Repo{}, fmt.Errorf("no repo called %q in %s", arg, strings.Join(c.Scan, ", "))
	case 1:
		return found[0], nil
	}
	msg := fmt.Sprintf("%d repos are called %q, so use a path:", len(found), arg)
	for _, r := range found {
		msg += "\n  " + r.Main
	}
	return Repo{}, errors.New(msg)
}
