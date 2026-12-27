package domain

import "strings"

var alwaysDisposable = []string{
	"node_modules", "target", "dist", "build", "out", "coverage", "__pycache__",
	".next", ".nuxt", ".output", ".turbo", ".vite", ".cache", ".astro",
	".svelte-kit", ".wrangler", ".terraform", ".pnpm-store", ".pytest_cache",
	".ruff_cache", ".mypy_cache", ".venv", "test-results", ".DS_Store",
}

// keepsakes returns the ignored paths a person might miss.
func (r Rules) keepsakes(files []IgnoredFile) []string {
	var keep []string
	for _, f := range files {
		if !f.Worthless && !r.disposable(f.Path) {
			keep = append(keep, f.Path)
		}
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
