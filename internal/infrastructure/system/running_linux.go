//go:build linux

package system

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Running reads /proc directly to list each visible process's working folder
// and executable path, falling back to lsof if /proc is unreadable.
func (Machine) Running() []string {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		out, _ := Run(20*time.Second, "", "lsof", "-w", "-d", "cwd,txt", "-Fn")
		var dirs []string
		for line := range strings.SplitSeq(out, "\n") {
			if dir, ok := strings.CutPrefix(line, "n/"); ok {
				dirs = append(dirs, "/"+dir)
			}
		}
		return dirs
	}
	var dirs []string
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		if _, err := strconv.Atoi(e.Name()); err != nil {
			continue
		}
		base := filepath.Join("/proc", e.Name())
		for _, link := range []string{"cwd", "exe"} {
			if target, err := os.Readlink(filepath.Join(base, link)); err == nil && strings.HasPrefix(target, "/") {
				dirs = append(dirs, target)
			}
		}
	}
	return dirs
}
