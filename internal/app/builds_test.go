package app_test

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/1homsi/lanes/internal/app"
	"github.com/1homsi/lanes/internal/domain"
)

const cargoTag = "Signature: 8a477f597d28d172789f06886806bc55\n# This file is a cache directory tag created by cargo.\n"

// target makes a build folder that was last used the given time before now.
func (w *world) target(dir string, age time.Duration) string {
	w.t.Helper()
	p := filepath.Join(dir, "target")
	write(w.t, filepath.Join(p, "CACHEDIR.TAG"), cargoTag)
	write(w.t, filepath.Join(p, "debug", ".cargo-lock"), "")
	write(w.t, filepath.Join(p, "debug", "app"), "program")
	if err := os.Chmod(filepath.Join(p, "debug", "app"), 0o755); err != nil {
		w.t.Fatal(err)
	}
	w.age(p, age)
	return p
}

func (w *world) age(dir string, age time.Duration) {
	w.t.Helper()
	when := w.s.Now().Add(-age)
	err := filepath.WalkDir(dir, func(p string, _ os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		return os.Chtimes(p, when, when)
	})
	if err != nil {
		w.t.Fatal(err)
	}
}

func (w *world) builds() (idle, kept []domain.Build) {
	w.t.Helper()
	idle, kept, failed, err := w.s.Builds(app.Scope{Repo: "app"})
	if err != nil || len(failed) > 0 {
		w.t.Fatal(err, failed)
	}
	return idle, kept
}

func rustWorld(t *testing.T) *world {
	w := newWorld(t)
	w.s.Now = time.Now
	write(t, filepath.Join(w.main, ".gitignore"), "target/\n")
	w.git(w.main, "commit", "-qam", "ignore builds")
	w.git(w.main, "push", "-q")
	return w
}

const week = 7 * 24 * time.Hour

func TestClearsIdleBuildsEverywhere(t *testing.T) {
	w := rustWorld(t)
	lane := w.lane("rust")
	write(t, filepath.Join(lane, "unsaved.txt"), "work")
	inMain, inLane := w.target(filepath.Join(w.main, "deep", "core"), week), w.target(lane, week)
	recent := w.target(filepath.Join(w.main, "busy"), time.Hour)
	idle, kept := w.builds()
	if len(idle) != 2 || len(kept) != 1 || kept[0].Path != recent {
		t.Fatalf("idle %v, kept %v", idle, kept)
	}
	for _, err := range w.s.ClearBuilds(idle) {
		if err != nil {
			t.Fatal(err)
		}
	}
	if exists(inMain) || exists(inLane) || !exists(recent) || !exists(filepath.Join(lane, "unsaved.txt")) {
		t.Fatal("cleared the wrong things")
	}
}

func TestIgnoresFoldersThatOnlyLookLikeBuilds(t *testing.T) {
	w := rustWorld(t)
	write(t, filepath.Join(w.main, "notes", "target", "mine.txt"), "not cargo's")
	tracked := w.target(filepath.Join(w.main, "tracked"), week)
	w.git(w.main, "add", "-f", filepath.Join(tracked, "debug", "app"))
	real := w.target(t.TempDir(), week)
	if err := os.MkdirAll(filepath.Join(w.main, "linked"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, filepath.Join(w.main, "linked", "target")); err != nil {
		t.Fatal(err)
	}
	if idle, kept := w.builds(); len(idle)+len(kept) != 0 {
		t.Fatalf("idle %v, kept %v", idle, kept)
	}
}

func TestKeepsFinishedApps(t *testing.T) {
	w := rustWorld(t)
	p := w.target(w.main, week)
	installer := filepath.Join(p, "aarch64-apple-darwin", "release", "bundle", "dmg", "App.dmg")
	write(t, installer, "installer")
	write(t, filepath.Join(p, "aarch64-apple-darwin", "release", "deps", "junk"), "junk")
	w.age(p, week)
	idle, _ := w.builds()
	if len(idle) != 1 {
		t.Fatal(idle)
	}
	if err := w.s.ClearBuilds(idle)[0]; err != nil {
		t.Fatal(err)
	}
	if !exists(installer) || exists(filepath.Join(p, "debug")) || exists(filepath.Join(p, "aarch64-apple-darwin", "release", "deps")) {
		t.Fatal("kept or cleared the wrong things")
	}
	if idle, kept := w.builds(); len(idle)+len(kept) != 0 {
		t.Fatal("offered again with nothing left to clear")
	}
}

func TestRunningABuiltProgramCountsAsUse(t *testing.T) {
	w := rustWorld(t)
	p := filepath.Join(w.target(w.main, week), "debug", "app")
	if err := os.Chtimes(p, time.Now(), time.Now().Add(-week)); err != nil {
		t.Fatal(err)
	}
	if idle, kept := w.builds(); len(idle) != 0 || len(kept) != 1 {
		t.Fatalf("idle %v, kept %v", idle, kept)
	}
}

func TestBuildStartedAfterListing(t *testing.T) {
	w := rustWorld(t)
	p := w.target(w.main, week)
	idle, _ := w.builds()
	f, err := os.Open(filepath.Join(p, "debug", ".cargo-lock"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	if err := w.s.ClearBuilds(idle)[0]; err == nil || !exists(filepath.Join(p, "debug", "app")) {
		t.Fatal("cleared a folder that is being built in", err)
	}
	if err := w.s.BuildFolders.Clear(idle[0]); err == nil || !exists(filepath.Join(p, "debug", "app")) {
		t.Fatal("Clear itself must respect the lock", err)
	}
}
