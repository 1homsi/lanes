package git

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/1homsi/lanes/internal/domain"
	"github.com/1homsi/lanes/internal/parallel"
)

// Repos implements app.Repos by searching the Scan folders.
type Repos struct {
	Scan []string
}

const maxDepth = 6

var skipDirs = map[string]bool{
	"node_modules": true, "target": true, "vendor": true, "dist": true,
	"build": true, "Library": true, "go": true,
}

// All returns every repository, sorted by path, and any orphaned worktrees.
func (r Repos) All() ([]domain.Repo, []string) {
	s := search{seen: map[string]bool{}}
	for _, dir := range r.Scan {
		s.walk(dir, 0)
	}
	var (
		mu    sync.Mutex
		repos = map[string]domain.Repo{}
	)
	parallel.Do(len(s.found), 8, func(i int) {
		// Several folders can belong to one repo; read each repo once.
		common, err := line(s.found[i], "rev-parse", "--path-format=absolute", "--git-common-dir")
		if err != nil {
			return
		}
		mu.Lock()
		_, known := repos[common]
		if !known {
			repos[common] = domain.Repo{}
		}
		mu.Unlock()
		if known {
			return
		}
		repo, err := r.At(s.found[i])
		mu.Lock()
		defer mu.Unlock()
		if err != nil {
			delete(repos, common)
			return
		}
		repos[common] = repo
	})
	list := make([]domain.Repo, 0, len(repos))
	for _, repo := range repos {
		list = append(list, repo)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Main < list[j].Main })
	sort.Strings(s.orphans)
	return list, s.orphans
}

// At reads the repository that dir belongs to.
func (Repos) At(dir string) (domain.Repo, error) {
	out, err := run(dir, "worktree", "list", "--porcelain", "-z")
	if err != nil {
		return domain.Repo{}, err
	}
	var all []domain.Worktree
	for block := range strings.SplitSeq(out, "\x00\x00") {
		var w domain.Worktree
		for field := range strings.SplitSeq(block, "\x00") {
			key, value, _ := strings.Cut(field, " ")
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
		return domain.Repo{}, os.ErrNotExist
	}
	main := all[0].Path // git always lists the main worktree first
	name := filepath.Base(main)
	if strings.HasPrefix(name, ".") {
		name = filepath.Base(filepath.Dir(main))
	}
	return domain.Repo{Name: strings.TrimSuffix(name, ".git"), Main: main, Worktrees: all[1:]}, nil
}

type search struct {
	seen           map[string]bool
	found, orphans []string
}

func (s *search) walk(dir string, depth int) {
	if depth > maxDepth || s.seen[dir] {
		return
	}
	s.seen[dir] = true
	if s.visit(dir) {
		// Agents drop worktrees here, and orphans are only visible on disk.
		nested, _ := filepath.Glob(filepath.Join(dir, ".claude", "worktrees", "*"))
		for _, n := range nested {
			if !s.seen[n] {
				s.seen[n] = true
				s.visit(n)
			}
		}
		// A scan folder can be a repository itself and still hold others.
		if depth > 0 {
			return
		}
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if e.IsDir() && !skipDirs[e.Name()] && !strings.HasPrefix(e.Name(), ".") {
			s.walk(filepath.Join(dir, e.Name()), depth+1)
		}
	}
}

// visit records dir if it is a repository or worktree.
func (s *search) visit(dir string) bool {
	info, err := os.Lstat(filepath.Join(dir, ".git"))
	if err != nil {
		return false
	}
	if !info.IsDir() && orphaned(dir) {
		s.orphans = append(s.orphans, dir)
	} else {
		s.found = append(s.found, dir)
	}
	return true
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
