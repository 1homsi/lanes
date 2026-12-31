// Package git reads and changes repositories through the git command.
package git

import (
	"errors"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/1homsi/lanes/internal/infrastructure/system"
)

func run(dir string, args ...string) (string, error) {
	return runFor(time.Minute, dir, args...)
}

// runFor runs git. Many commands read the records of all worktrees first, and
// fail if one is only half written because another chat is making it right now.
// They haven't done anything by then, so they're tried again.
func runFor(limit time.Duration, dir string, args ...string) (string, error) {
	var out string
	var err error
	for try := range 6 {
		time.Sleep(time.Duration(try) * 100 * time.Millisecond)
		out, err = system.Run(limit, dir, "git", args...)
		if err == nil || !halfWritten(err) {
			break
		}
	}
	return out, err
}

func halfWritten(err error) bool {
	msg := err.Error()
	return strings.Contains(msg, "failed to read") && strings.Contains(msg, "worktrees/")
}

func line(dir string, args ...string) (string, error) {
	out, err := run(dir, args...)
	return strings.TrimSpace(out), err
}

func count(dir string, args ...string) (int, error) {
	out, err := line(dir, append([]string{"rev-list", "--count"}, args...)...)
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(out)
}

// isAncestor separates "no" (exit status 1) from "git could not tell".
func isAncestor(dir, commit, of string) (bool, error) {
	_, err := run(dir, "merge-base", "--is-ancestor", commit, of)
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 {
		return false, nil
	}
	return err == nil, err
}

func defaultBranch(dir string) string {
	refs := []string{"refs/remotes/origin/main", "refs/remotes/origin/master"}
	if ref, err := line(dir, "symbolic-ref", "-q", "refs/remotes/origin/HEAD"); err == nil && ref != "" {
		refs = append([]string{ref}, refs...)
	}
	for _, ref := range refs {
		if _, err := run(dir, "rev-parse", "-q", "--verify", ref+"^{commit}"); err == nil {
			return ref
		}
	}
	return ""
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}
