// Package system runs commands and asks about this computer.
package system

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// Run runs a command and returns its output, with stderr in the error.
func Run(limit time.Duration, dir, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	cmd.Env = environ()
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); err != nil {
		if msg := strings.TrimSpace(errOut.String()); msg != "" {
			return out.String(), fmt.Errorf("%s: %w", msg, err)
		}
		return out.String(), err
	}
	return out.String(), nil
}

// environ drops variables that would point git at some other repository, which
// happens when lanes is started from a git hook.
func environ() []string {
	var env []string
	for _, kv := range os.Environ() {
		switch key, _, _ := strings.Cut(kv, "="); key {
		case "GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_COMMON_DIR", "GIT_PREFIX":
		default:
			env = append(env, kv)
		}
	}
	// Optional locks would let our own `git status` rewrite the index, which
	// disturbs running agents and makes every lane look recently used.
	return append(env, "GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0", "LC_ALL=C")
}

// Machine implements app.Machine.
type Machine struct{}

// Running lists the working folder of every process we can see, and the program
// it runs. lsof exits
// non-zero when it can't read some of them, so only its output counts.
func (Machine) Running() []string {
	out, _ := Run(20*time.Second, "", "lsof", "-w", "-d", "cwd,txt", "-Fn")
	var dirs []string
	for line := range strings.SplitSeq(out, "\n") {
		if dir, ok := strings.CutPrefix(line, "n/"); ok {
			dirs = append(dirs, "/"+dir)
		}
	}
	return dirs
}

// DiskUseKB returns 0 when it can't tell.
func (Machine) DiskUseKB(path string) int64 {
	out, _ := Run(2*time.Minute, "", "du", "-sk", path)
	size, _, _ := strings.Cut(out, "\t")
	kb, _ := strconv.ParseInt(strings.TrimSpace(size), 10, 64)
	return kb
}

// RemoveIfEmpty relies on os.Remove refusing a folder with anything in it.
func (Machine) RemoveIfEmpty(dir string) { _ = os.Remove(dir) }
