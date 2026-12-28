package git

import (
	"errors"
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
	"venv": true, "__pycache__": true, "Pods": true, "DerivedData": true,
}

// All returns every repository, sorted by path, and any orphaned worktrees.
func (r Repos) All() ([]domain.Repo, []string) {
	s := newSearch()
	s.walkRoots(r.Scan)
	return r.loadAll(s.found, nil), sorted(s.orphans)
}

// Named finds repositories whose name matches name without running git on
// unrelated repositories.
func (r Repos) Named(name string) []domain.Repo {
	s := newSearch()
	s.walkRoots(r.Scan)
	return r.loadAll(s.found, func(main string) bool { return repoName(main) == name })
}

// Under returns the repository that dir belongs to, plus any configured scan
// repositories below dir, without scanning unrelated scan folders.
func (r Repos) Under(dir string) ([]domain.Repo, []string) {
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		dir = real
	}
	dir = filepath.Clean(dir)

	current, err := r.At(dir)
	if err == nil {
		if !r.scanWithin(current.Main) {
			s := newSearch()
			s.visitNestedOrphans(current.Main)
			if dir != current.Main {
				s.visitNestedOrphans(dir)
			}
			return []domain.Repo{current}, sorted(s.orphans)
		}
		// A scan folder is at or inside current.Main, so nested repos may live below dir.
		s := newSearch()
		s.visitNestedOrphans(current.Main)
		if roots := r.overlapRoots(dir); len(roots) > 0 {
			s.walkRoots(roots)
		}
		repos := r.loadAll(s.found, func(main string) bool {
			return main == current.Main || domain.Within(main, dir)
		})
		listed := false
		for _, repo := range repos {
			if repo.Main == current.Main {
				listed = true
				break
			}
		}
		if !listed {
			repos = append(repos, current)
			sort.Slice(repos, func(i, j int) bool { return repos[i].Main < repos[j].Main })
		}
		var orphans []string
		for _, o := range s.orphans {
			if domain.Within(o, dir) || domain.Within(o, current.Main) {
				orphans = append(orphans, o)
			}
		}
		return repos, sorted(orphans)
	}

	// dir is not inside a repo; walk only the configured scan folders that overlap dir.
	roots := r.overlapRoots(dir)
	if len(roots) == 0 {
		return nil, nil
	}
	s := newSearch()
	s.walkRoots(roots)
	repos := r.loadAll(s.found, func(main string) bool { return domain.Within(main, dir) })
	var orphans []string
	for _, o := range s.orphans {
		if domain.Within(o, dir) {
			orphans = append(orphans, o)
		}
	}
	return repos, sorted(orphans)
}

func (r Repos) canonicalScan(scan string) string {
	if real, err := filepath.EvalSymlinks(scan); err == nil {
		scan = real
	}
	return filepath.Clean(scan)
}

// scanWithin reports whether any configured scan folder is at or inside dir.
func (r Repos) scanWithin(dir string) bool {
	for _, scan := range r.Scan {
		if domain.Within(r.canonicalScan(scan), dir) {
			return true
		}
	}
	return false
}

// overlapRoots returns the roots to walk for dir: dir itself if it lies within
// a configured scan folder, plus any configured scan folders below dir.
func (r Repos) overlapRoots(dir string) []string {
	var roots []string
	addedDir := false
	for _, scan := range r.Scan {
		s := r.canonicalScan(scan)
		switch {
		case domain.Within(dir, s):
			if !addedDir {
				roots = append(roots, dir)
				addedDir = true
			}
		case domain.Within(s, dir):
			roots = append(roots, s)
		}
	}
	return roots
}

// loadAll resolves discovered repo/worktree folders into deduplicated Repos.
// If keepMain is non-nil, candidates whose main worktree path doesn't match are
// skipped before running git.
func (r Repos) loadAll(found []string, keepMain func(main string) bool) []domain.Repo {
	var (
		mu    sync.Mutex
		repos = map[string]domain.Repo{}
	)
	parallel.Do(len(found), 8, func(i int) {
		dir := found[i]
		// Several folders can belong to one repo; read each repo once.
		common, ok := commonDir(dir)
		if !ok {
			var err error
			common, err = line(dir, "rev-parse", "--path-format=absolute", "--git-common-dir")
			if err != nil {
				return
			}
		}
		if keepMain != nil && !keepMain(mainFromCommon(common)) {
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
		repo, err := r.loadRepo(dir, common)
		mu.Lock()
		defer mu.Unlock()
		if err != nil || (keepMain != nil && !keepMain(repo.Main)) {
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
	return list
}

// loadRepo reads a repository, skipping `git worktree list` when the main
// worktree has no linked worktrees.
func (r Repos) loadRepo(dir, common string) (domain.Repo, error) {
	if info, err := os.Lstat(filepath.Join(dir, ".git")); err == nil && info.IsDir() {
		entries, err := os.ReadDir(filepath.Join(common, "worktrees"))
		if errors.Is(err, os.ErrNotExist) || (err == nil && len(entries) == 0) {
			main := dir
			if real, err := filepath.EvalSymlinks(dir); err == nil {
				main = real
			}
			return domain.Repo{Name: repoName(main), Main: main}, nil
		}
	}
	return r.At(dir)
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
	return domain.Repo{Name: repoName(main), Main: main, Worktrees: all[1:]}, nil
}

func repoName(main string) string {
	name := filepath.Base(main)
	if strings.HasPrefix(name, ".") {
		name = filepath.Base(filepath.Dir(main))
	}
	return strings.TrimSuffix(name, ".git")
}

func mainFromCommon(common string) string {
	if filepath.Base(common) == ".git" {
		return filepath.Dir(common)
	}
	return common
}

// commonDir resolves the git common directory from .git on disk without
// spawning git.
func commonDir(dir string) (string, bool) {
	gitPath := filepath.Join(dir, ".git")
	info, err := os.Lstat(gitPath)
	if err != nil {
		return "", false
	}
	if info.IsDir() {
		if real, err := filepath.EvalSymlinks(gitPath); err == nil {
			return real, true
		}
		return filepath.Clean(gitPath), true
	}
	gitdir, ok := readGitDirFile(gitPath, dir)
	if !ok {
		return "", false
	}
	if raw, err := os.ReadFile(filepath.Join(gitdir, "commondir")); err == nil {
		cd := strings.TrimSpace(string(raw))
		if !filepath.IsAbs(cd) {
			cd = filepath.Join(gitdir, cd)
		}
		if real, err := filepath.EvalSymlinks(cd); err == nil {
			return real, true
		}
		return filepath.Clean(cd), true
	}
	if real, err := filepath.EvalSymlinks(gitdir); err == nil {
		return real, true
	}
	return filepath.Clean(gitdir), true
}

func readGitDirFile(gitFile, dir string) (string, bool) {
	data, err := os.ReadFile(gitFile)
	if err != nil {
		return "", false
	}
	target, ok := strings.CutPrefix(strings.TrimSpace(string(data)), "gitdir: ")
	if !ok {
		return "", false
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(dir, target)
	}
	return filepath.Clean(target), true
}

type search struct {
	mu             sync.Mutex
	seen           map[string]bool
	found, orphans []string
}

func newSearch() *search {
	return &search{seen: map[string]bool{}}
}

func (s *search) markSeen(dir string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.seen[dir] {
		return false
	}
	s.seen[dir] = true
	return true
}

func (s *search) addFound(dir string) {
	s.mu.Lock()
	s.found = append(s.found, dir)
	s.mu.Unlock()
}

func (s *search) addOrphan(dir string) {
	s.mu.Lock()
	s.orphans = append(s.orphans, dir)
	s.mu.Unlock()
}

// walkRoots walks each scan root, fanning out immediate subdirectories in
// parallel so large workspace trees are traversed quickly.
func (s *search) walkRoots(roots []string) {
	var subdirs []string
	for _, dir := range roots {
		if !s.markSeen(dir) {
			continue
		}
		if s.visit(dir) {
			s.visitNested(dir)
		}
		entries, _ := os.ReadDir(dir)
		for _, e := range entries {
			if e.IsDir() && !skipDirs[e.Name()] && !strings.HasPrefix(e.Name(), ".") {
				subdirs = append(subdirs, filepath.Join(dir, e.Name()))
			}
		}
	}
	parallel.Do(len(subdirs), 8, func(i int) {
		s.walk(subdirs[i], 1)
	})
}

func (s *search) walk(dir string, depth int) {
	if depth > maxDepth || !s.markSeen(dir) {
		return
	}
	if s.visit(dir) {
		s.visitNested(dir)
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

func (s *search) visitNested(dir string) {
	// Agents drop worktrees here, and orphans are only visible on disk.
	nested, _ := filepath.Glob(filepath.Join(dir, ".claude", "worktrees", "*"))
	for _, n := range nested {
		if s.markSeen(n) {
			s.visit(n)
		}
	}
}

func (s *search) visitNestedOrphans(dir string) {
	nested, _ := filepath.Glob(filepath.Join(dir, ".claude", "worktrees", "*"))
	for _, n := range nested {
		if !s.markSeen(n) {
			continue
		}
		info, err := os.Lstat(filepath.Join(n, ".git"))
		if err == nil && !info.IsDir() && orphaned(n) {
			s.addOrphan(n)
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
		s.addOrphan(dir)
	} else {
		s.addFound(dir)
	}
	return true
}

func orphaned(dir string) bool {
	target, ok := readGitDirFile(filepath.Join(dir, ".git"), dir)
	if !ok {
		return false
	}
	_, err := os.Stat(target)
	return os.IsNotExist(err)
}

func sorted(items []string) []string {
	sort.Strings(items)
	return items
}
