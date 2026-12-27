// Command lanes keeps git worktrees in one place and clears the finished ones.
package main

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

const usage = `lanes: one place for every worktree

  lanes [repo]                 show worktrees and what state they're in
  lanes new [repo] <name>      make one in ~/lanes/<repo>/<name> and print its path
  lanes clean [repo]           remove the finished ones, after asking

list and clean cover the repo or folder you're in. Name a repo to pick another,
or use --all for every repo.

Options
  list:   --size  measure disk use (slower)     --json  for scripts
  new:    --from <ref>  start somewhere other than the default branch
  clean:  --dry-run  only show what would go    --yes   don't ask

clean never touches uncommitted changes, unpushed commits, open pull requests or
ignored files it doesn't recognise, and it always keeps the branch.
`

func main() {
	if err := cli(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "lanes:", err)
		os.Exit(1)
	}
}

func cli(args []string) error {
	cmd := "list"
	if len(args) > 0 {
		switch args[0] {
		case "list", "new", "clean":
			cmd, args = args[0], args[1:]
		case "help", "-h", "--help":
			fmt.Print(usage)
			return nil
		}
	}
	fl := flag.NewFlagSet("lanes "+cmd, flag.ContinueOnError)
	fl.Usage = func() { fmt.Fprint(os.Stderr, usage) }
	var size, asJSON, yes, dry, all bool
	var from string
	if cmd != "new" {
		fl.BoolVar(&all, "all", false, "")
	}
	switch cmd {
	case "list":
		fl.BoolVar(&size, "size", false, "")
		fl.BoolVar(&asJSON, "json", false, "")
	case "new":
		fl.StringVar(&from, "from", "", "")
	case "clean":
		fl.BoolVar(&yes, "yes", false, "")
		fl.BoolVar(&dry, "dry-run", false, "")
	}
	// The flag package stops at the first plain word; allow flags after it too.
	var words []string
	for {
		if err := fl.Parse(args); err != nil {
			return err
		}
		if fl.NArg() == 0 {
			break
		}
		words = append(words, fl.Arg(0))
		args = fl.Args()[1:]
	}
	c, err := loadConfig()
	if err != nil {
		return err
	}

	if cmd == "new" {
		if len(words) == 0 || len(words) > 2 {
			return fmt.Errorf("usage: lanes new [repo] <name>")
		}
		repo := ""
		if len(words) == 2 {
			repo = words[0]
		}
		r, err := pickRepo(c, repo)
		if err != nil {
			return err
		}
		path, start, err := newLane(c, r, words[len(words)-1], from)
		if err != nil {
			return err
		}
		fmt.Fprintf(os.Stderr, "🎳 new lane in %s, from %s\n", r.Name, start)
		fmt.Println(path) // stdout is only the path, so cd "$(lanes new x)" works
		return nil
	}

	if len(words) > 1 {
		return fmt.Errorf("expected at most one repo")
	}
	only := ""
	if len(words) == 1 {
		only = words[0]
	}
	if all && only != "" {
		return fmt.Errorf("use either a repo name or --all")
	}
	lanes, orphans, err := survey(c, only, all)
	if err != nil {
		return err
	}
	if cmd == "clean" {
		return clean(c, lanes, yes, dry)
	}
	if size {
		measure(lanes)
	}
	if asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(map[string]any{"lanes": lanes, "orphans": orphans})
	}
	show(lanes, orphans)
	return nil
}

func survey(c Config, only string, all bool) ([]Lane, []string, error) {
	repos, orphans := findRepos(c)
	if only == "" && !all {
		here, err := os.Getwd()
		if err != nil {
			return nil, nil, err
		}
		repos, orphans = nearby(repos, orphans, here)
		if len(repos) == 0 {
			return nil, nil, fmt.Errorf("no repos in this folder, try lanes --all")
		}
	}
	in := newInspector(c)
	type job struct {
		r Repo
		w Worktree
	}
	var jobs []job
	matched := only == ""
	for _, r := range repos {
		if only != "" && r.Name != only {
			continue
		}
		matched = true
		for _, w := range r.Worktrees {
			jobs = append(jobs, job{r, w})
		}
	}
	if !matched {
		return nil, nil, fmt.Errorf("no repo called %q", only)
	}
	if only != "" {
		orphans = nil
	}
	lanes := make([]Lane, len(jobs))
	parallel(len(jobs), 8, func(i int) { lanes[i] = in.Inspect(jobs[i].r, jobs[i].w) })
	return lanes, orphans, nil
}

func clean(c Config, lanes []Lane, yes, dry bool) error {
	var ready []Lane
	leftover := 0
	for _, l := range lanes {
		if l.Removable {
			ready = append(ready, l)
		} else if l.State == Leftover {
			leftover++
		}
	}
	if leftover > 0 {
		defer fmt.Printf("%s merged or empty, but kept for ignored files. Run lanes to see them.\n", plural(leftover, "lane"))
	}
	if len(ready) == 0 {
		fmt.Println("Nothing to clear.")
		return nil
	}
	measure(ready)
	show(ready, nil)
	if dry {
		return nil
	}
	if !yes {
		fmt.Printf("\nClear %s? Branches are kept. [y/N] ", plural(len(ready), "lane"))
		answer, _ := bufio.NewReader(os.Stdin).ReadString('\n')
		if a := strings.ToLower(strings.TrimSpace(answer)); a != "y" && a != "yes" {
			fmt.Println("Left everything alone.")
			return nil
		}
	}
	in := newInspector(c) // fresh clock and process list
	errs := make([]error, len(ready))
	var freed atomic.Int64
	parallel(len(ready), 4, func(i int) {
		if errs[i] = in.remove(ready[i]); errs[i] == nil {
			freed.Add(ready[i].SizeKB)
		}
	})
	failed := 0
	for i, err := range errs {
		if err != nil {
			failed++
			fmt.Printf("  kept %s: %v\n", tilde(ready[i].Path), err)
		}
	}
	cheer := "🎳 Strike!"
	if failed > 0 {
		cheer = "🎳 Spare."
	}
	fmt.Printf("%s %s cleared, up to %s back\n", cheer, plural(len(ready)-failed, "lane"), human(freed.Load()))
	if failed > 0 {
		return fmt.Errorf("%s kept", plural(failed, "lane"))
	}
	return nil
}

func measure(lanes []Lane) {
	parallel(len(lanes), 6, func(i int) {
		if lanes[i].State == Gone {
			return
		}
		out, _ := run(2*time.Minute, "", "du", "-sk", lanes[i].Path)
		if f := strings.Fields(out); len(f) > 0 {
			lanes[i].SizeKB, _ = strconv.ParseInt(f[0], 10, 64)
		}
	})
}

var icons = map[State]string{
	Finished: "🏁", Empty: "🌱", Gone: "👻", Review: "🚧", Dirty: "✋",
	Unpushed: "📦", Pushed: "📤", Leftover: "🔎", InUse: "🏃", Unsure: "❔",
}

func show(lanes []Lane, orphans []string) {
	lanes = append([]Lane(nil), lanes...)
	sort.SliceStable(lanes, func(i, j int) bool {
		a, b := lanes[i], lanes[j]
		if a.repo.Main != b.repo.Main {
			return a.repo.Main < b.repo.Main
		}
		if a.Removable != b.Removable {
			return a.Removable
		}
		if a.State != b.State {
			return a.State < b.State
		}
		return a.Path < b.Path
	})
	last, ready := "", 0
	for i, l := range lanes {
		if l.repo.Main != last {
			if i > 0 {
				fmt.Println()
			}
			last = l.repo.Main
			fmt.Printf("%s  %s\n", l.Repo, tilde(l.repo.Main))
		}
		if l.Removable {
			ready++
		}
		size := ""
		if l.SizeKB > 0 {
			size = human(l.SizeKB)
		}
		name := l.Branch
		if name == "" {
			name = "(detached)"
		}
		fmt.Printf("  %s %-38s %8s  %s\n       %s\n", icons[l.State], name, size, l.Note, tilde(l.Path))
	}
	if len(orphans) > 0 {
		fmt.Println("\nLeft behind: their repo no longer knows them, so check these by hand")
		for _, o := range orphans {
			fmt.Println("  🧳", tilde(o))
		}
	}
	fmt.Printf("\n%s, %d ready to clear\n", plural(len(lanes), "lane"), ready)
}

func tilde(p string) string {
	if home, err := os.UserHomeDir(); err == nil && within(p, home) {
		return "~" + strings.TrimPrefix(p, home)
	}
	return p
}

func human(kb int64) string {
	switch {
	case kb >= 1e6:
		return fmt.Sprintf("%.1f GB", float64(kb)*1024/1e9)
	case kb >= 1e3:
		return fmt.Sprintf("%.0f MB", float64(kb)*1024/1e6)
	}
	return fmt.Sprintf("%d KB", kb)
}

func short(d time.Duration) string {
	switch {
	case d >= 48*time.Hour:
		return fmt.Sprintf("%d days", int(d.Hours()/24))
	case d >= 2*time.Hour:
		return fmt.Sprintf("%d hours", int(d.Hours()))
	}
	return fmt.Sprintf("%d minutes", max(0, int(d.Minutes())))
}

func plural(n int, what string) string {
	if n == 1 {
		return "1 " + what
	}
	return fmt.Sprintf("%d %ss", n, what)
}

func summary(items []string) string {
	if len(items) <= 3 {
		return strings.Join(items, ", ")
	}
	return fmt.Sprintf("%s and %d more", strings.Join(items[:3], ", "), len(items)-3)
}
