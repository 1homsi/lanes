package domain

import "strings"

var alwaysDisposable = []string{
	"node_modules", "target", "dist", "build", "out", "coverage", "__pycache__",
	".next", ".nuxt", ".output", ".turbo", ".vite", ".cache", ".astro",
	".svelte-kit", ".wrangler", ".terraform", ".pnpm-store", ".pytest_cache",
	".ruff_cache", ".mypy_cache", ".venv", "test-results", ".DS_Store",
}

// keepsakes returns the ignored paths a person might miss. Disposable paths
// are filtered before calling worthless so build folders aren't inspected.
func (r Rules) keepsakes(paths []string, worthless func(string) bool) []string {
	var keep []string
	for _, p := range paths {
		if r.disposable(p) || worthless(p) {
			continue
		}
		keep = append(keep, p)
	}
	return keep
}

func (r Rules) disposable(path string) bool {
	path = strings.TrimSuffix(path, "/")
	if strings.HasSuffix(path, ".log") || strings.HasSuffix(path, ".tsbuildinfo") {
		return true
	}
	parts := strings.Split(path, "/")
	for _, list := range [][]string{alwaysDisposable, r.Disposable} {
		for _, d := range list {
			d = strings.Trim(d, "/")
			if strings.Contains(d, "/") {
				if Within(path, d) {
					return true
				}
				continue
			}
			for _, part := range parts {
				if d != "" && part == d {
					return true
				}
			}
		}
	}
	return false
}
