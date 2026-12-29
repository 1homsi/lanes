package system

import (
	"strconv"
	"strings"
	"time"
)

// listProcesses asks lsof and ps. lsof exits non-zero when it can't read some
// processes, so only its output counts. Without ps nothing looks like a helper,
// and every folder counts as in use.
func listProcesses() []process {
	files, _ := Run(20*time.Second, "", "lsof", "-w", "-d", "cwd,txt", "-Fpfn")
	all := parseLsof(files)
	names, _ := Run(20*time.Second, "", "ps", "-axww", "-o", "pid=,ppid=,comm=")
	commands, _ := Run(20*time.Second, "", "ps", "-axww", "-o", "pid=,args=")
	return withCommands(all, names, commands)
}

func parseLsof(out string) []process {
	var all []process
	kind := ""
	for line := range strings.SplitSeq(out, "\n") {
		if line == "" {
			continue
		}
		value := line[1:]
		switch line[0] {
		case 'p':
			pid, _ := strconv.Atoi(value)
			all, kind = append(all, process{pid: pid}), ""
		case 'f':
			kind = value
		case 'n':
			if len(all) == 0 || !strings.HasPrefix(value, "/") {
				continue
			}
			if p := &all[len(all)-1]; kind == "cwd" {
				p.folder = value
			} else {
				p.files = append(p.files, value)
			}
		}
	}
	return all
}

// withCommands adds parents and arguments. ps joins arguments with spaces, so the
// program's own name, which can contain spaces too, comes from a separate column.
func withCommands(all []process, names, commands string) []process {
	type entry struct {
		parent int
		name   string
	}
	entries := map[int]entry{}
	for line := range strings.SplitSeq(names, "\n") {
		pid, rest := cutNumber(line)
		parent, name := cutNumber(rest)
		entries[pid] = entry{parent, name}
	}
	args := map[int][]string{}
	for line := range strings.SplitSeq(commands, "\n") {
		pid, command := cutNumber(line)
		if name := entries[pid].name; name != "" && strings.HasPrefix(command+" ", name+" ") {
			args[pid] = append([]string{name}, strings.Fields(command[len(name):])...)
		} else {
			args[pid] = strings.Fields(command)
		}
	}
	for i := range all {
		all[i].parent, all[i].args = entries[all[i].pid].parent, args[all[i].pid]
	}
	return all
}

func cutNumber(line string) (int, string) {
	number, rest, _ := strings.Cut(strings.TrimSpace(line), " ")
	n, _ := strconv.Atoi(number)
	return n, strings.TrimSpace(rest)
}
