package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"slices"
	"time"

	"github.com/polymorphicat/one-lsp/internal/deps"
	"github.com/polymorphicat/one-lsp/internal/protocol"
)

type pendingDefinition struct{}

type sourceQuery struct {
	id        json.RawMessage
	root, uri string
	pos       protocol.Position
	version   int
}

type sourceJob struct {
	artifact deps.SourceRequest
	queries  []sourceQuery
}

// The session owns all mutable state, output and indexing. Only the HTTP
// transfer runs on a worker. Coalesce clicks on the same module and keep
// the queue short so failed network requests cannot hold up the editor.
type sourceQueue struct {
	groups []string
	jobs   []sourceJob
	retry  map[string]time.Time
	fetch  func(context.Context, deps.SourceRequest) error
	cancel context.CancelFunc
	done   <-chan error
}

func (s *session) queueSource(id json.RawMessage, uri string, pos protocol.Position, defs []protocol.Location) bool {
	q := &s.sources
	if len(q.groups) == 0 || id == nil || q.fetch == nil {
		return false
	}
	root, path, binary := s.index.ImportDependency(uri, pos, defs)
	if path == "" || !s.inScope(filePath(uri)) {
		return false
	}
	report := s.reports[root]
	// Imported classpaths already chose exact source-set versions. Never
	// guess a dependency outside the active compile or test configuration.
	if binary == "" && report.Tool != "" {
		return false
	}
	a, ok := deps.PlanSource(binary, path, report.Missing, q.groups)
	if !ok || time.Now().Before(q.retry[a.String()]) {
		return false
	}
	query := sourceQuery{id, root, uri, pos, s.open[uri].Version}
	for i := range q.jobs {
		job := &q.jobs[i]
		if job.artifact == a {
			if len(job.queries) >= 32 {
				return false
			}
			job.queries = append(job.queries, query)
			return true
		}
	}
	if len(q.jobs) >= 4 {
		return false
	}
	q.jobs = append(q.jobs, sourceJob{a, []sourceQuery{query}})
	if len(q.jobs) == 1 {
		s.nextDownload()
	}
	return true
}

func (s *session) nextDownload() {
	q := &s.sources
	if len(q.jobs) == 0 {
		q.done, q.cancel = nil, nil
		s.progress("ready", 0, 0)
		return
	}
	s.progress("download", 0, 0)
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	done := make(chan error, 1)
	q.cancel, q.done = cancel, done
	fetch, artifact := q.fetch, q.jobs[0].artifact
	go func() {
		defer cancel()
		done <- fetch(ctx, artifact)
	}()
}

func (s *session) finishDownload(out io.Writer, err error) error {
	q := &s.sources
	job := q.jobs[0]
	q.jobs = slices.Delete(q.jobs, 0, 1)
	if err != nil {
		log.Printf("source download %s: %v", job.artifact, err)
		if q.retry == nil || len(q.retry) >= 128 {
			q.retry = map[string]time.Time{}
		}
		q.retry[job.artifact.String()] = time.Now().Add(time.Minute)
		if errors.Is(err, deps.ErrRateLimited) {
			// Stop the whole session's automatic traffic on Retry-After.
			q.groups = nil
			for _, pending := range q.jobs {
				job.queries = append(job.queries, pending.queries...)
			}
			q.jobs = nil
		}
	}
	refreshed := map[string]bool{}
	for _, query := range job.queries {
		if job.artifact.NeedsBinary() && !refreshed[query.root] {
			s.runRoots([]string{filePath(query.root)}, s.reloadClasspath)
			refreshed[query.root] = true
		}
		// Resolve again against the current index. Never return a location
		// from a previous document version or a stale classpath.
		defs := []protocol.Location{}
		if s.open[query.uri].Version == query.version {
			defs = s.index.Definition(query.uri, query.pos)
		}
		if err := reply(out, query.id, defs, nil); err != nil {
			return err
		}
	}
	s.nextDownload()
	return nil
}

func (s *session) cancelDownload(out io.Writer, id json.RawMessage) error {
	q := &s.sources
	for i := range q.jobs {
		job := &q.jobs[i]
		for j, query := range job.queries {
			if string(id) != string(query.id) {
				continue
			}
			job.queries = slices.Delete(job.queries, j, j+1)
			if len(job.queries) == 0 {
				q.jobs = slices.Delete(q.jobs, i, i+1)
				if i == 0 {
					q.cancel()
					s.nextDownload()
				}
			}
			return reply(out, id, nil, requestCancelled())
		}
	}
	return nil
}
