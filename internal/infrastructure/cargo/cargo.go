// Package cargo finds, measures and clears the build folders Rust leaves behind.
package cargo

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"

	"github.com/1homsi/lanes/internal/domain"
	"github.com/1homsi/lanes/internal/infrastructure/system"
)

// Builds implements app.Builds.
type Builds struct{}

// In asks git which ignored folders there are. Git only names a folder when
// nothing in it is tracked, so a match can't hold committed files.
func (Builds) In(checkout string) ([]string, error) {
	if _, err := os.Stat(filepath.Join(checkout, ".git")); errors.Is(err, fs.ErrNotExist) {
		return nil, nil // deleted, bare, or no longer a checkout
	}
	out, err := system.Run(2*time.Minute, checkout, "git", "ls-files", "--others", "--ignored", "--exclude-standard", "--directory", "-z")
	if err != nil {
		return nil, err
	}
	var found []string
	for p := range strings.SplitSeq(out, "\x00") {
		if dir, ok := strings.CutSuffix(p, "/"); ok && filepath.Base(dir) == "target" {
			if dir = filepath.Join(checkout, dir); madeByCargo(dir) {
				found = append(found, dir)
			}
		}
	}
	return found, nil
}

// madeByCargo looks for the tag cargo puts in every build folder it makes.
func madeByCargo(dir string) bool {
	if info, err := os.Lstat(dir); err != nil || !info.IsDir() {
		return false // a link could lead anywhere
	}
	tag, err := os.ReadFile(filepath.Join(dir, "CACHEDIR.TAG"))
	return err == nil && strings.Contains(string(tag), "created by cargo")
}

// apps matches where Tauri and cargo-bundle put finished apps and installers:
// <profile>/bundle or <platform>/<profile>/bundle.
var apps = regexp.MustCompile(`^([^/]+/)?[^/]+/bundle$`)

// Read counts a running build as Busy. Programs are used by running them, which
// only shows in when they were last opened.
func (Builds) Read(path string) (domain.Build, error) {
	b := domain.Build{Path: path}
	if !madeByCargo(path) {
		return b, errors.New("not a cargo build folder")
	}
	locks, err := lock(path)
	if errors.Is(err, errBusy) {
		b.Busy = true
	} else if err != nil {
		return b, err
	}
	unlock(locks)                // only looking, so don't make anyone's build wait
	counted := map[uint64]bool{} // cargo links the same file into several places
	err = filepath.WalkDir(path, func(p string, d fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) {
			return nil // a build is busy in here
		} else if err != nil {
			return err
		}
		rel, _ := filepath.Rel(path, p)
		if d.IsDir() && apps.MatchString(rel) && hasFiles(p) {
			b.Keep = append(b.Keep, p)
			return fs.SkipDir
		}
		info, err := d.Info()
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		} else if err != nil {
			return err
		}
		if d.IsDir() || rel == "CACHEDIR.TAG" {
			return nil
		}
		b.LastUsed = later(b.LastUsed, info.ModTime())
		st := info.Sys().(*syscall.Stat_t)
		if info.Mode().IsRegular() && info.Mode()&0o111 != 0 {
			b.LastUsed = later(b.LastUsed, opened(st))
		}
		if !counted[st.Ino] {
			counted[st.Ino] = true
			b.SizeKB += st.Blocks / 2
		}
		return nil
	})
	return b, err
}

// Clear holds cargo's own locks while deleting, so a build that starts now waits.
func (Builds) Clear(b domain.Build) error {
	if !madeByCargo(b.Path) {
		return errors.New("not a cargo build folder")
	}
	locks, err := lock(b.Path)
	if err != nil {
		return err
	}
	defer unlock(locks)
	if len(b.Keep) == 0 {
		return os.RemoveAll(b.Path)
	}
	return clearAround(b.Path, b)
}

// clearAround empties dir but leaves the kept folders, whatever leads to them,
// and the tag that marks this as a build folder.
func clearAround(dir string, b domain.Build) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		p := filepath.Join(dir, e.Name())
		kept, leads := p == filepath.Join(b.Path, "CACHEDIR.TAG"), false
		for _, k := range b.Keep {
			kept = kept || p == k
			leads = leads || domain.Within(k, p)
		}
		switch {
		case kept:
		case leads:
			err = clearAround(p, b)
		default:
			err = os.RemoveAll(p)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

var errBusy = errors.New("a build is running")

// lock takes every lock cargo uses in a build folder, without waiting.
func lock(target string) ([]*os.File, error) {
	var held []*os.File
	for _, depth := range []string{"", "*", "*/*"} {
		names, _ := filepath.Glob(filepath.Join(escape(target), depth, ".cargo*lock"))
		for _, name := range names {
			f, err := os.Open(name)
			if errors.Is(err, fs.ErrNotExist) {
				continue
			} else if err != nil {
				unlock(held)
				return nil, err
			}
			held = append(held, f)
			if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
				unlock(held)
				if errors.Is(err, syscall.EWOULDBLOCK) {
					return nil, errBusy
				}
				return nil, err
			}
		}
	}
	return held, nil
}

// unlock releases each lock outright. Closing the file isn't enough: a process
// that is starting right now briefly holds a copy, and the lock with it.
func unlock(files []*os.File) {
	for _, f := range files {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		f.Close()
	}
}

var escape = strings.NewReplacer(`\`, `\\`, `*`, `\*`, `?`, `\?`, `[`, `\[`).Replace

func hasFiles(dir string) bool {
	entries, err := os.ReadDir(dir)
	return err != nil || len(entries) > 0
}

func later(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}
