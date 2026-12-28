package git

import (
	"os"
	"path/filepath"
	"testing"
)

func TestHiddenFileFromIndex(t *testing.T) {
	dir := t.TempDir()
	mustGit := func(args ...string) {
		t.Helper()
		if _, err := run(dir, args...); err != nil {
			t.Fatalf("git %v: %v", args, err)
		}
	}
	mustGit("init", "-q")
	mustGit("config", "user.name", "t")
	mustGit("config", "user.email", "t@example.com")
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	mustGit("add", "a.txt")
	mustGit("commit", "-qm", "init")

	idx := filepath.Join(dir, ".git", "index")

	// Clean index: parsed cleanly with no hidden files.
	if got, ok := hiddenFileFromIndex(idx, dir); !ok || got != "" {
		t.Fatalf("clean index: got (%q, %v), want (\"\", true)", got, ok)
	}

	// assume-unchanged detected directly.
	mustGit("update-index", "--assume-unchanged", "a.txt")
	if got, ok := hiddenFileFromIndex(idx, dir); !ok || got != "a.txt" {
		t.Fatalf("assume-unchanged: got (%q, %v), want (\"a.txt\", true)", got, ok)
	}
	mustGit("update-index", "--no-assume-unchanged", "a.txt")

	// skip-worktree detected directly.
	mustGit("update-index", "--skip-worktree", "a.txt")
	if got, ok := hiddenFileFromIndex(idx, dir); !ok || got != "a.txt" {
		t.Fatalf("skip-worktree: got (%q, %v), want (\"a.txt\", true)", got, ok)
	}

	// Absent skip-worktree file (sparse checkout) is ignored.
	if err := os.Remove(filepath.Join(dir, "a.txt")); err != nil {
		t.Fatal(err)
	}
	if got, ok := hiddenFileFromIndex(idx, dir); !ok || got != "" {
		t.Fatalf("absent skip-worktree: got (%q, %v), want (\"\", true)", got, ok)
	}

	// Corrupt index returns ok=false so caller falls back to git.
	if err := os.WriteFile(idx, []byte("garbage"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, ok := hiddenFileFromIndex(idx, dir); ok {
		t.Fatal("corrupt index should return ok=false")
	}
}
