// Package copies keeps ignored files from removed lanes for a while.
package copies

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/1homsi/lanes/internal/domain"
)

// Folder implements app.Copies. It holds <repo>/<time>-<lane>, and only its
// owner can read it, because ignored files often hold passwords.
type Folder string

const stamp = "20060102-150405"

// Save copies paths into a new folder.
func (f Folder) Save(l domain.Lane, paths []string, at time.Time) (string, error) {
	parent := filepath.Join(string(f), l.Repo.Name)
	if err := os.MkdirAll(parent, 0o700); err != nil {
		return "", err
	}
	if err := os.Chmod(string(f), 0o700); err != nil {
		return "", err
	}
	dir := filepath.Join(parent, at.UTC().Format(stamp)+"-"+filepath.Base(l.Worktree.Path))
	if err := os.Mkdir(dir, 0o700); err != nil {
		return "", err
	}
	for _, p := range paths {
		if err := copyTree(filepath.Join(l.Worktree.Path, p), filepath.Join(dir, p)); err != nil {
			return "", errors.Join(err, os.RemoveAll(dir))
		}
	}
	return dir, nil
}

// DropBefore goes by the time in each folder's name, and leaves anything else
// it finds alone.
func (f Folder) DropBefore(then time.Time) error {
	repos, err := os.ReadDir(string(f))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	var errs []error
	for _, repo := range repos {
		parent := filepath.Join(string(f), repo.Name())
		if !repo.IsDir() {
			continue
		}
		saved, err := os.ReadDir(parent)
		errs = append(errs, err)
		for _, dir := range saved {
			if made, ok := madeAt(dir.Name()); ok && made.Before(then) {
				errs = append(errs, os.RemoveAll(filepath.Join(parent, dir.Name())))
			}
		}
		_ = os.Remove(parent) // refuses unless it's empty
	}
	return errors.Join(errs...)
}

func madeAt(name string) (time.Time, bool) {
	if len(name) <= len(stamp) || name[len(stamp)] != '-' {
		return time.Time{}, false
	}
	made, err := time.Parse(stamp, name[:len(stamp)])
	return made, err == nil
}

func copyTree(from, to string) error {
	if err := os.MkdirAll(filepath.Dir(to), 0o700); err != nil {
		return err
	}
	return filepath.WalkDir(from, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(from, p)
		if err != nil {
			return err
		}
		dest := filepath.Join(to, rel)
		switch {
		case d.IsDir():
			return os.MkdirAll(dest, 0o700)
		case d.Type()&fs.ModeSymlink != 0:
			target, err := os.Readlink(p)
			if err != nil {
				return err
			}
			return os.Symlink(target, dest)
		case d.Type().IsRegular():
			return copyFile(p, dest)
		}
		return nil // sockets and pipes hold nothing once their program is gone
	})
}

func copyFile(from, to string) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	info, err := in.Stat()
	if err != nil {
		return err
	}
	out, err := os.OpenFile(to, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600|info.Mode()&0o100)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if err := errors.Join(err, out.Close()); err != nil {
		return err
	}
	return os.Chtimes(to, info.ModTime(), info.ModTime())
}
