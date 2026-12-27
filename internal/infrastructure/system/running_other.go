//go:build !linux

package system

import (
	"strings"
	"time"
)

// Running lists the working folder of every process we can see, and the program
// it runs. lsof exits non-zero when it can't read some of them, so only its
// output counts.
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
