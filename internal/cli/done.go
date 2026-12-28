package cli

import (
	"errors"
	"fmt"
	"os"

	"github.com/1homsi/lanes/internal/app"
	"github.com/1homsi/lanes/internal/domain"
)

func done(s *app.Service, words []string, here string) error {
	repo, name := repoAndName(words)
	l, cleared, err := s.Done(repo, name, here)
	if cleared.Copy != "" {
		fmt.Printf("Copied its ignored files (%s) to %s for %s.\n",
			domain.SomeOf(l.Ignored), tilde(cleared.Copy), days(s.Rules.SaveFor))
	}
	if err != nil {
		if l.Worktree.Path == "" {
			return err
		}
		return fmt.Errorf("kept %s: %w", tilde(l.Worktree.Path), err)
	}
	kept := ""
	if l.Worktree.Branch != "" {
		kept = fmt.Sprintf(", branch %s kept", l.Worktree.Branch)
	}
	fmt.Printf("🎳 cleared %s%s\n", tilde(l.Worktree.Path), kept)
	dropOldCopies(s)
	return nil
}

// dropOldCopies only warns, because the lanes themselves went fine.
func dropOldCopies(s *app.Service) {
	if err := s.DropOldCopies(); err != nil {
		fmt.Fprintln(os.Stderr, "couldn't delete old copies of ignored files:", err)
	}
}

func setup(s *app.Service, files []string, opt options) error {
	plan, err := s.PlanSetup(files)
	if err != nil {
		return err
	}
	if len(plan) == 0 {
		return errors.New("found no coding agents, so name the file yours reads: lanes setup <file>")
	}
	var todo []app.RuleChange
	broken := 0
	for _, c := range plan {
		what := "will add the rule"
		switch {
		case c.Err != nil:
			what = "skipping: " + c.Err.Error()
			broken++
		case c.Current:
			what = "up to date"
		default:
			todo = append(todo, c)
		}
		fmt.Printf("  %-12s %s\n               %s\n", c.Agent, tilde(c.Path), what)
	}
	if len(todo) > 0 && !opt.dryRun {
		if !opt.yes && !confirm(fmt.Sprintf("\nTell agents to use lanes in %s? The rest of each file stays as it is. [y/N] ", domain.Count(len(todo), "file"))) {
			fmt.Println("Left everything alone.")
			return nil
		}
		for _, c := range todo {
			if err := s.Setup(c); err != nil {
				broken++
				fmt.Fprintln(os.Stderr, "lanes:", err)
			}
		}
		if broken == 0 {
			fmt.Println("Done. New chats will use lanes.")
		}
	}
	if broken > 0 {
		return fmt.Errorf("%s not set up", domain.Count(broken, "file"))
	}
	return nil
}
