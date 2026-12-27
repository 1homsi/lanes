package main

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

// Repo is a repository together with every worktree git has on record for it,
// wherever on disk those are.
type Repo struct {
	Name      string
	Main      string
	Worktrees []Worktree
}

// Worktree is one entry of `git worktree list`, leaving out the main one.
type Worktree struct {
	Path   string
	Head   string
	Branch string // empty when detached
	Locked bool
}

const maxDepth = 6

var skipDirs = map[string]bool{
	"node_modules": true, "target": true, "vendor": true, "dist": true,
	"build": true, "Library": true, "go": true,
}

// findRepos walks the scan folders. It also returns orphans: worktree folders
// whose repository no longer knows about them.
func findRepos(c Config) ([]Repo, []string) {
	var starts, orphans []string
	seen := map[string]bool{}
	var walk func(dir string, depth int)
	visit := func(dir string) (isRepo bool) {
		info, err := os.Lstat(filepath.Join(dir, ".git"))
		if err != nil {
			return false
		}
		if !info.IsDir() && orphaned(dir) {
			orphans = append(orphans, dir)
			return true
		}
		starts = append(starts, dir)
		return true
	}
	walk = func(dir string, depth int) {
		if depth > maxDepth || seen[dir] {
			return
		}
		seen[dir] = true
		if visit(dir) {
			// Agents drop worktrees here, and orphans are only visible on disk.
			nested, _ := filepath.Glob(filepath.Join(dir, ".claude", "worktrees", "*"))
			for _, n := range nested {
				if !seen[n] {
					seen[n] = true
					visit(n)
				}
			}
			// A scan folder can be a repository itself and still hold others.
			if depth > 0 {
				return
			}
		}
		entries, _ := os.ReadDir(dir)
		for _, e := range entries {
			if e.IsDir() && !skipDirs[e.Name()] && (!strings.HasPrefix(e.Name(), ".") || e.Name() == ".repo.git") {
				walk(filepath.Join(dir, e.Name()), depth+1)
			}
		}
	}
	for _, s := range append([]string{c.Root}, c.Scan...) {
		walk(s, 0)
	}

	var (
		mu    sync.Mutex
		repos = map[string]Repo{}
	)
	parallel(len(starts), 8, func(i int) {
		common, err := gitLine(starts[i], "rev-parse", "--path-format=absolute", "--git-common-dir")
		if err != nil {
			return
		}
		mu.Lock()
		_, known := repos[common]
		if !known {
			repos[common] = Repo{}
		}
		mu.Unlock()
		if known {
			return
		}
		r, err := readRepo(starts[i])
		mu.Lock()
		defer mu.Unlock()
		if err != nil {
			delete(repos, common)
			return
		}
		repos[common] = r
	})
	list := make([]Repo, 0, len(repos))
	for _, r := range repos {
		list = append(list, r)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Main < list[j].Main })
	sort.Strings(orphans)
	return list, orphans
}

// nearby keeps the repository that here belongs to, plus any below it. A repo's
// worktrees come along wherever they are on disk.
func nearby(repos []Repo, orphans []string, here string) ([]Repo, []string) {
	if real, err := filepath.EvalSymlinks(here); err == nil {
		here = real
	}
	current, err := readRepo(here)
	inRepo := err == nil
	var near []Repo
	for _, r := range repos {
		if inRepo && r.Main == current.Main {
			inRepo = false // already found by the scan
			near = append(near, r)
		} else if within(r.Main, here) {
			near = append(near, r)
		}
	}
	if inRepo {
		near = append(near, current)
	}
	var left []string
	for _, o := range orphans {
		if within(o, here) || (err == nil && within(o, current.Main)) {
			left = append(left, o)
		}
	}
	return near, left
}

func orphaned(dir string) bool {
	data, err := os.ReadFile(filepath.Join(dir, ".git"))
	if err != nil {
		return false
	}
	target, ok := strings.CutPrefix(strings.TrimSpace(string(data)), "gitdir: ")
	if !ok {
		return false
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(dir, target)
	}
	_, err = os.Stat(target)
	return os.IsNotExist(err)
}

func readRepo(dir string) (Repo, error) {
	out, err := git(dir, "worktree", "list", "--porcelain", "-z")
	if err != nil {
		return Repo{}, err
	}
	var all []Worktree
	for block := range strings.SplitSeq(out, "\x00\x00") {
		var w Worktree
		for line := range strings.SplitSeq(block, "\x00") {
			key, value, _ := strings.Cut(line, " ")
			switch key {
			case "worktree":
				w.Path = value
			case "HEAD":
				w.Head = value
			case "branch":
				w.Branch = strings.TrimPrefix(value, "refs/heads/")
			case "locked":
				w.Locked = true
			}
		}
		if w.Path != "" {
			all = append(all, w)
		}
	}
	if len(all) == 0 {
		return Repo{}, os.ErrNotExist
	}
	main := all[0].Path // git always lists the main worktree first
	name := filepath.Base(main)
	if strings.HasPrefix(name, ".") {
		name = filepath.Base(filepath.Dir(main))
	}
	return Repo{Name: strings.TrimSuffix(name, ".git"), Main: main, Worktrees: all[1:]}, nil
}

// parallel calls fn for 0..n-1, at most limit at a time.
func parallel(n, limit int, fn func(int)) {
	var wg sync.WaitGroup
	slots := make(chan struct{}, limit)
	for i := range n {
		slots <- struct{}{}
		wg.Go(func() {
			defer func() { <-slots }()
			fn(i)
		})
	}
	wg.Wait()
}
