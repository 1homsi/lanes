package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// remove deletes one lane after judging it again from scratch, since minutes
// may have passed since it was listed. It never forces and never deletes the
// branch, so commits stay in the repository.
func (in *Inspector) remove(l Lane) error {
	repo, err := readRepo(l.repo.Main)
	if err != nil {
		return err
	}
	for _, w := range repo.Worktrees {
		if w.Path != l.Path {
			continue
		}
		again := in.Inspect(repo, w)
		if !again.Removable || w.Head != l.head {
			return fmt.Errorf("changed since it was listed: %s", again.Note)
		}
		if _, err := run(15*time.Minute, repo.Main, "git", "worktree", "remove", w.Path); err != nil {
			return err
		}
		// Tidy the per-repo folder; this fails harmlessly unless it's empty.
		if parent := filepath.Dir(w.Path); filepath.Dir(parent) == in.Config.Root {
			_ = os.Remove(parent)
		}
		return nil
	}
	return errors.New("git no longer lists it")
}
