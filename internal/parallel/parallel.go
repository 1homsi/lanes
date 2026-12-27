// Package parallel runs independent work side by side.
package parallel

import "sync"

// Do calls fn for 0..n-1, at most limit at a time.
func Do(n, limit int, fn func(int)) {
	var wg sync.WaitGroup
	slots := make(chan struct{}, limit)
	for i := range n {
		slots <- struct{}{}
		wg.Go(func() {
			defer func() { <-slots }()
			fn(i)
		})
	}
	wg.Wait()
}
