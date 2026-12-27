package github

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"

	"github.com/1homsi/lanes/internal/domain"
)

// mergedCache stores proven-merged PR lookups keyed by (remote, branch, commit).
// Only answers with at least one MERGED PR and no OPEN PR are stored: a merged
// PR is immutable, and any new commit on the branch changes the key.
type mergedCache map[string][]domain.PullRequest

var (
	cacheMu     sync.Mutex
	cachedStore mergedCache
	cacheLoaded bool
)

// CachedMerged returns a previously cached merged-PR answer for b without
// waiting on any network request.
func CachedMerged(b Branch) ([]domain.PullRequest, bool) {
	cacheMu.Lock()
	defer cacheMu.Unlock()
	if !cacheLoaded {
		cachedStore = loadMergedCache()
		cacheLoaded = true
	}
	prs, ok := cachedStore[cacheKey(b)]
	return prs, ok
}

func cacheKey(b Branch) string {
	return b.Remote + "\x00" + b.Name + "\x00" + b.Commit
}

func cachePath() string {
	if os.Getenv("LANES_NO_CACHE") != "" {
		return ""
	}
	dir, err := os.UserCacheDir()
	if err != nil || dir == "" {
		return ""
	}
	return filepath.Join(dir, "lanes", "merged-prs.json")
}

func loadMergedCache() mergedCache {
	p := cachePath()
	if p == "" {
		return nil
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return mergedCache{}
	}
	var c mergedCache
	if err := json.Unmarshal(data, &c); err != nil {
		return mergedCache{}
	}
	return c
}

func saveMergedCache(c mergedCache) {
	p := cachePath()
	if p == "" || len(c) == 0 {
		return
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return
	}
	data, err := json.Marshal(c)
	if err != nil {
		return
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return
	}
	_ = os.Rename(tmp, p)
}

func isCacheableMerged(a Answer) bool {
	if a.Err != nil || len(a.PullRequests) == 0 {
		return false
	}
	hasMerged := false
	for _, pr := range a.PullRequests {
		if pr.State == domain.Open {
			return false
		}
		if pr.State == domain.Merged {
			hasMerged = true
		}
	}
	return hasMerged
}
