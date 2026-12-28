package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"
	"sync"

	"github.com/1homsi/lanes/internal/domain"
)

var icons = map[domain.State]string{
	domain.Finished: "🏁", domain.Empty: "🌱", domain.Gone: "👻", domain.Review: "🚧",
	domain.Dirty: "✋", domain.Unpushed: "📦", domain.Pushed: "📤", domain.Leftover: "🔎",
	domain.InUse: "🏃", domain.Unsure: "❔",
}

// show prints lanes grouped by repo, ready ones first. Sizes may be nil.
func show(lanes []domain.Lane, sizes []int64, orphans []string) {
	order := make([]int, len(lanes))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(i, j int) bool {
		a, b := lanes[order[i]], lanes[order[j]]
		if a.Repo.Main != b.Repo.Main {
			return a.Repo.Main < b.Repo.Main
		}
		if a.Removable != b.Removable {
			return a.Removable
		}
		if a.State != b.State {
			return a.State < b.State
		}
		return a.Worktree.Path < b.Worktree.Path
	})
	last, ready := "", 0
	for n, i := range order {
		l := lanes[i]
		if l.Repo.Main != last {
			if n > 0 {
				fmt.Println()
			}
			last = l.Repo.Main
			fmt.Printf("%s  %s\n", l.Repo.Name, tilde(last))
		}
		if l.Removable {
			ready++
		}
		size := ""
		if sizes != nil && sizes[i] > 0 {
			size = human(sizes[i])
		}
		name := l.Worktree.Branch
		if name == "" {
			name = "(detached)"
		}
		fmt.Printf("  %s %-38s %8s  %s\n       %s\n", icons[l.State], name, size, l.Note, tilde(l.Worktree.Path))
	}
	if len(orphans) > 0 {
		fmt.Println("\nLeft behind: their repo no longer knows them, so check these by hand")
		for _, o := range orphans {
			fmt.Println("  🧳", tilde(o))
		}
	}
	fmt.Printf("\n%s, %d ready to clear\n", domain.Count(len(lanes), "lane"), ready)
}

func showJSON(lanes []domain.Lane, sizes []int64, orphans []string) error {
	type row struct {
		Repo      string       `json:"repo"`
		Path      string       `json:"path"`
		Branch    string       `json:"branch,omitempty"`
		State     domain.State `json:"state"`
		Note      string       `json:"note"`
		Removable bool         `json:"removable"`
		Ignored   []string     `json:"ignored,omitempty"`
		SizeKB    int64        `json:"size_kb,omitempty"`
	}
	rows := make([]row, len(lanes))
	for i, l := range lanes {
		rows[i] = row{Repo: l.Repo.Name, Path: l.Worktree.Path, Branch: l.Worktree.Branch,
			State: l.State, Note: l.Note, Removable: l.Removable, Ignored: l.Ignored}
		if sizes != nil {
			rows[i].SizeKB = sizes[i]
		}
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(map[string]any{"lanes": rows, "orphans": orphans})
}

var homeDir = sync.OnceValue(func() string {
	home, _ := os.UserHomeDir()
	return home
})

func tilde(p string) string {
	if home := homeDir(); home != "" && domain.Within(p, home) {
		return "~" + strings.TrimPrefix(p, home)
	}
	return p
}

func human(kb int64) string {
	switch {
	case kb >= 1e6:
		return fmt.Sprintf("%.1f GB", float64(kb)*1024/1e9)
	case kb >= 1e3:
		return fmt.Sprintf("%.0f MB", float64(kb)*1024/1e6)
	}
	return fmt.Sprintf("%d KB", kb)
}
