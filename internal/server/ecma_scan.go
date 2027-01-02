package server

import (
	"runtime"
	"sync"

	"github.com/polymorphicat/one-lsp/internal/lexical"
)

// The first reverse lookup scans every pending script. Keep eligibility,
// progress and all index changes on the session loop. A snapshot has only
// its revision-bound peek and must use it for every candidate.
func (q *loadQuery) scanECMAHints(related func(string) bool, hints map[string][]string) []string {
	workers := min(4, runtime.GOMAXPROCS(0))
	if q.newPeek == nil || workers < 2 || len(q.files)-q.loaded < 256 {
		return q.scanCandidates(related, func(path string, data []byte) bool {
			return !lexical.AddECMAHints(hints, path, data)
		})
	}

	// A reader lends its scratch bytes only until the next read. Consume
	// them in the same worker and exchange only immutable path strings.
	parts := make([]struct {
		hints    map[string][]string
		fallback []string
	}, workers)
	paths := make(chan string, workers)
	ctx := q.ctx
	var group sync.WaitGroup
	for i := range parts {
		part := &parts[i]
		part.hints = make(map[string][]string)
		read := q.newPeek()
		group.Go(func() {
			for path := range paths {
				if ctx != nil && ctx.Err() != nil {
					continue // Drain any paths already dispatched before cancellation.
				}
				data, err := read(path)
				if err != nil || !lexical.AddECMAHints(part.hints, path, data) {
					part.fallback = append(part.fallback, path)
				}
			}
		})
	}
	q.visitCandidates(related, func(path string) { paths <- path })
	close(paths)
	group.Wait()

	// Both loadFiles and the caller walk sort before loading. No worker
	// order can affect which file is parsed first.
	var fallback []string
	for _, part := range parts {
		if q.cancelled() {
			return nil
		}
		fallback = append(fallback, part.fallback...)
		for key, callers := range part.hints {
			if previous := hints[key]; previous != nil {
				callers = append(previous, callers...)
			}
			hints[key] = callers
		}
	}
	return fallback
}
