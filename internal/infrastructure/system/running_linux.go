//go:build linux

package system

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Running reads /proc directly to list each visible process's working folder
// and executable path, falling back to lsof if /proc is unreadable.
func (Machine) Running() []string {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return inUse(listProcesses())
	}
	var all []process
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil || !e.IsDir() {
			continue
		}
		all = append(all, readProcess(pid, filepath.Join("/proc", e.Name())))
	}
	return inUse(all)
}

func readProcess(pid int, dir string) process {
	p := process{pid: pid}
	if folder, err := os.Readlink(filepath.Join(dir, "cwd")); err == nil && filepath.IsAbs(folder) {
		p.folder = folder
	}
	if exe, err := os.Readlink(filepath.Join(dir, "exe")); err == nil && filepath.IsAbs(exe) {
		p.files = []string{exe}
	}
	if raw, err := os.ReadFile(filepath.Join(dir, "cmdline")); err == nil && len(raw) > 0 {
		p.args = strings.Split(strings.TrimRight(string(raw), "\x00"), "\x00")
	}
	// The name in stat is in brackets and can hold anything, so read after it:
	// state, then the parent.
	if raw, err := os.ReadFile(filepath.Join(dir, "stat")); err == nil {
		if i := strings.LastIndexByte(string(raw), ')'); i >= 0 {
			if fields := strings.Fields(string(raw[i+1:])); len(fields) > 1 {
				p.parent, _ = strconv.Atoi(fields[1])
			}
		}
	}
	return p
}
