// Package parallel does the same for many things at once.
package parallel

import (
	"context"
	"runtime"
	"sync"
	"sync/atomic"
)

// Each does something for each number below n on all processors, until the context is done.
func Each(ctx context.Context, n int, do func(i int)) error {
	var next atomic.Int64
	var working sync.WaitGroup
	for range min(n, runtime.GOMAXPROCS(0)) {
		working.Go(func() {
			for ctx.Err() == nil {
				i := int(next.Add(1)) - 1
				if i >= n {
					return
				}
				do(i)
			}
		})
	}
	working.Wait()
	return ctx.Err()
}
