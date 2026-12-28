package cargo

import (
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// A process that is just starting holds copies of our open files for a moment,
// and with them any lock that was only released by closing the file. Lanes
// starts git all the time, so its own locks must not outlive unlock.
func TestUnlockWhileProcessesStart(t *testing.T) {
	target := t.TempDir()
	if err := os.WriteFile(filepath.Join(target, ".cargo-lock"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	stop := make(chan struct{})
	var wg sync.WaitGroup
	defer wg.Wait()
	defer close(stop)
	for range 4 {
		wg.Go(func() {
			for {
				select {
				case <-stop:
					return
				default:
					_ = exec.Command("true").Run()
				}
			}
		})
	}
	for end := time.Now().Add(time.Second); time.Now().Before(end); {
		held, err := lock(target)
		if err != nil {
			t.Fatal("our own lock was still held: ", err)
		}
		unlock(held)
	}
}
