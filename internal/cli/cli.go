// Package cli is the command line: it reads arguments and prints results.
package cli

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"

	"github.com/1homsi/lanes/internal/app"
	"github.com/1homsi/lanes/internal/domain"
)

const usage = `lanes: one place for every worktree

  lanes [repo]                 show worktrees and what state they're in
  lanes new [repo] <name>      make one in ~/lanes/<repo>/<name> and print its path
  lanes clean [repo]           remove the finished ones, after asking
  lanes clean --builds [repo]  clear Rust build folders unused for 3 days
  lanes version                print the version

list and clean cover the repo or folder you're in. Name a repo to pick another,
or use --all for every repo.

Options
  list:   --size  measure disk use (slower)     --json  for scripts
  new:    --from <ref>  start somewhere other than the default branch
          --no-fetch    skip fetching from origin
  clean:  --dry-run  only show what would go    --yes   don't ask

clean never touches uncommitted changes, unpushed commits, open pull requests or
ignored files it doesn't recognise, and it always keeps the branch.

clean --builds keeps every lane and all code. It covers main checkouts too, skips
running builds, and keeps finished apps.
`

// version is filled in by the release build.
var version = "dev"

// currentVersion falls back to what `go install` records.
func currentVersion() string {
	if info, ok := debug.ReadBuildInfo(); ok && version == "dev" && strings.HasPrefix(info.Main.Version, "v") {
		return info.Main.Version
	}
	return version
}

type options struct {
	size, json, all, yes, dryRun, builds, noFetch bool
	from                                          string
}

// Run runs one command. The application is only built once the arguments make
// sense, so help works even with a broken config.
func Run(args []string, build func() (*app.Service, error)) error {
	cmd := "list"
	if len(args) > 0 {
		switch args[0] {
		case "list", "new", "clean":
			cmd, args = args[0], args[1:]
		case "help", "-h", "--help":
			fmt.Print(usage)
			return nil
		case "version", "--version":
			fmt.Println("lanes", currentVersion())
			return nil
		}
	}
	opt, words, err := parse(cmd, args)
	if errors.Is(err, flag.ErrHelp) {
		return nil
	} else if err != nil {
		return err
	}
	here, err := os.Getwd()
	if err != nil {
		return err
	}
	if here, err = filepath.EvalSymlinks(here); err != nil {
		return err
	}
	s, err := build()
	if err != nil {
		return err
	}
	if cmd == "new" {
		return create(s, words, opt, here)
	}

	scope := app.Scope{All: opt.all, Here: here}
	if len(words) == 1 {
		scope.Repo = words[0]
	}
	if opt.builds {
		return cleanBuilds(s, scope, opt)
	}
	lanes, orphans, err := s.List(scope)
	if err != nil {
		return err
	}
	if cmd == "clean" {
		return clean(s, lanes, opt)
	}
	var sizes []int64
	if opt.size {
		sizes = s.Measure(lanes)
	}
	if opt.json {
		return showJSON(lanes, sizes, orphans)
	}
	show(lanes, sizes, orphans)
	return nil
}

func parse(cmd string, args []string) (opt options, words []string, err error) {
	fl := flag.NewFlagSet("lanes "+cmd, flag.ContinueOnError)
	fl.Usage = func() { fmt.Fprint(os.Stderr, usage) }
	switch cmd {
	case "list":
		fl.BoolVar(&opt.all, "all", false, "")
		fl.BoolVar(&opt.size, "size", false, "")
		fl.BoolVar(&opt.json, "json", false, "")
	case "clean":
		fl.BoolVar(&opt.all, "all", false, "")
		fl.BoolVar(&opt.yes, "yes", false, "")
		fl.BoolVar(&opt.dryRun, "dry-run", false, "")
		fl.BoolVar(&opt.builds, "builds", false, "")
	case "new":
		fl.StringVar(&opt.from, "from", "", "")
		fl.BoolVar(&opt.noFetch, "no-fetch", false, "")
	}
	// The flag package stops at the first plain word; allow flags after it too.
	for {
		if err := fl.Parse(args); err != nil {
			return opt, nil, err
		}
		if fl.NArg() == 0 {
			break
		}
		words = append(words, fl.Arg(0))
		args = fl.Args()[1:]
	}
	switch {
	case cmd == "new" && (len(words) == 0 || len(words) > 2):
		err = errors.New("usage: lanes new [repo] <name>")
	case cmd != "new" && len(words) > 1:
		err = errors.New("expected at most one repo")
	case opt.all && len(words) > 0:
		err = errors.New("use either a repo name or --all")
	}
	return opt, words, err
}

func create(s *app.Service, words []string, opt options, here string) error {
	repo, name := "", words[0]
	if len(words) == 2 {
		repo, name = words[0], words[1]
	}
	made, err := s.Create(repo, name, opt.from, here, opt.noFetch)
	if err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "🎳 new lane in %s, from %s\n", made.Repo, made.Start)
	fmt.Println(made.Path) // stdout is only the path, so cd "$(lanes new x)" works
	return nil
}

func clean(s *app.Service, lanes []domain.Lane, opt options) error {
	var ready []domain.Lane
	leftover := 0
	for _, l := range lanes {
		if l.Removable {
			ready = append(ready, l)
		} else if l.State == domain.Leftover {
			leftover++
		}
	}
	if leftover > 0 {
		defer fmt.Printf("%s merged or empty, but kept for ignored files. Run lanes to see them.\n", domain.Count(leftover, "lane"))
	}
	if len(ready) == 0 {
		fmt.Println("Nothing to clear.")
		return nil
	}
	var sizes []int64
	if !opt.yes || opt.dryRun {
		sizes = s.Measure(ready)
	}
	show(ready, sizes, nil)
	if opt.dryRun {
		return nil
	}
	if !opt.yes && !confirm(fmt.Sprintf("\nClear %s? Branches are kept. [y/N] ", domain.Count(len(ready), "lane"))) {
		fmt.Println("Left everything alone.")
		return nil
	}
	var freed int64
	failed := 0
	for i, err := range s.Clean(ready) {
		if err != nil {
			failed++
			fmt.Printf("  kept %s: %v\n", tilde(ready[i].Worktree.Path), err)
			continue
		}
		if sizes != nil {
			freed += sizes[i]
		}
	}
	cheer := "🎳 Strike!"
	if failed > 0 {
		cheer = "🎳 Spare."
	}
	if sizes != nil {
		fmt.Printf("%s %s cleared, up to %s back\n", cheer, domain.Count(len(ready)-failed, "lane"), human(freed))
	} else {
		fmt.Printf("%s %s cleared\n", cheer, domain.Count(len(ready)-failed, "lane"))
	}
	if failed > 0 {
		return fmt.Errorf("%s kept", domain.Count(failed, "lane"))
	}
	return nil
}

func confirm(question string) bool {
	fmt.Print(question)
	answer, _ := bufio.NewReader(os.Stdin).ReadString('\n')
	answer = strings.ToLower(strings.TrimSpace(answer))
	return answer == "y" || answer == "yes"
}
