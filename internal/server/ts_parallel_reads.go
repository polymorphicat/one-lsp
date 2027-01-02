package server

import (
	"context"
	"runtime"
	"sync"
	"sync/atomic"
)

// The session loop joins every worker before servicing another message.
// Keep private scratch readers across batches of this scan only. Neither
// a borrowed buffer nor an in-flight job may cross a yield to the client.
type tsReadGroup []tsProjectReader

func (g *tsReadGroup) run(ctx context.Context, count int, reader func() tsProjectReader, visit func(int, tsProjectReader) bool) bool {
	n := min(4, runtime.GOMAXPROCS(0), count)
	for len(*g) < n {
		*g = append(*g, reader())
	}
	var wg sync.WaitGroup
	var next atomic.Int64
	var stopped atomic.Bool
	for _, read := range (*g)[:n] {
		wg.Go(func() {
			for !stopped.Load() && ctx.Err() == nil {
				i := int(next.Add(1)) - 1
				if i >= count {
					return
				}
				if !visit(i, read) {
					stopped.Store(true)
					return
				}
			}
		})
	}
	wg.Wait()
	return !stopped.Load() && ctx.Err() == nil
}
