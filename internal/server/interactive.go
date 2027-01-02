package server

import (
	"context"
	"encoding/json"
	"hash/maphash"
	"path/filepath"
	"slices"
	"unicode/utf8"

	"github.com/polymorphicat/one-lsp/internal/lexical"
	"github.com/polymorphicat/one-lsp/internal/protocol"
)

// Execute on the session loop, even when a definition is serviced between
// batches. Restore the enclosing request's cancellation and monitoring state
// before resuming its compiler work.
func (s *session) executeFrame(frame incoming, monitor *MemoryMonitor) (any, *rpcError) {
	previous := s.ctx
	if frame.ctx != nil {
		s.ctx = frame.ctx
		defer func() { s.ctx = previous }()
	}
	if frame.done != nil {
		defer frame.done()
	}
	if frame.ctx != nil && frame.ctx.Err() != nil {
		return nil, requestCancelled()
	}
	busy := monitor.begin(frame.req.Method)
	if busy != nil {
		defer busy.Add(-1)
	}
	result, failure := s.dispatch(frame.req)
	if frame.ctx != nil && frame.ctx.Err() != nil {
		if _, pending := result.(pendingDefinition); !pending {
			return nil, requestCancelled()
		}
	}
	return result, failure
}

// A client often sends definition/reference pairs in one burst. Let short
// lookups pass a bounded number of reads on open scripts. Everything else
// (especially edits and shutdown) is a barrier. Deferred reads keep FIFO
// order within a cost class.
const (
	maxInterleavedDefinitions = 12
	maxDeferredReferences     = 8
	maxDeferredFrameSize      = 8 << 10
	scriptCallerBatch         = 64
)

type interactiveReads struct {
	messages   <-chan incoming
	pending    *incoming
	references []incoming
	remaining  int
	yielding   bool
	waiting    bool
}

// queued drains earlier references before the first barrier. The caller
// handles cancellation and replies exactly as for newly received frames.
func (q *interactiveReads) queued() (incoming, bool) {
	if len(q.references) > 0 {
		frame := q.references[0]
		q.references[0] = incoming{}
		q.references = q.references[1:]
		return frame, true
	}
	if q.pending == nil {
		return incoming{}, false
	}
	frame := *q.pending
	q.pending = nil
	return frame, true
}

// takeScriptRead has the same queue and budget for immediate and delayed
// arrivals. Only a definition may pass. The first barrier stays behind any
// previously deferred references and prevents taking another message.
func (q *interactiveReads) takeScriptRead(s *session, f incoming) bool {
	if s.openScriptRead(f) {
		if f.req.Method == "textDocument/definition" {
			q.remaining--
			return true
		}
		if len(q.references) < maxDeferredReferences {
			q.references = append(q.references, f)
			return false
		}
	}
	q.pending = &f
	return false
}

func (q *interactiveReads) next(s *session) (incoming, bool) {
	for !q.waiting && q.pending == nil && q.remaining > 0 {
		select {
		case f := <-q.messages:
			if q.takeScriptRead(s, f) {
				return f, true
			}
		default:
			return incoming{}, false
		}
	}
	return incoming{}, false
}

// Wait on the session loop only while a compiler worker owns an immutable
// copy. Do not enter a second wait from a nested definition or a deferred
// reference. A caller that owns the worker must still join it on return.
func (q *interactiveReads) waitForTSBuild(ctx context.Context, s *session, done <-chan struct{}, answer func(incoming) bool) {
	if q.waiting || q.yielding || done == nil {
		return
	}
	q.waiting = true
	defer func() { q.waiting = false }()
	for q.pending == nil && q.remaining > 0 && ctx.Err() == nil {
		// Prioritize completed work over an already full inbox.
		select {
		case <-done:
			return
		default:
		}
		select {
		case <-done:
			return
		case <-ctx.Done():
			return
		case f := <-q.messages:
			if q.takeScriptRead(s, f) && !answer(f) {
				return
			}
		}
	}
}

func (s *session) openScriptRead(frame incoming) bool {
	r := frame.req
	if frame.taken != nil || frame.err != nil || frame.invalid || r.ID == nil || len(r.Params)+len(r.ID) > maxDeferredFrameSize {
		return false
	}
	if r.Method != "textDocument/definition" && r.Method != "textDocument/references" {
		return false
	}
	var p struct {
		Document struct {
			URI string `json:"uri"`
		} `json:"textDocument"`
		Position *struct {
			Line      *uint32 `json:"line"`
			Character *uint32 `json:"character"`
		} `json:"position"`
	}
	if json.Unmarshal(r.Params, &p) != nil {
		return false
	}
	if r.Method == "textDocument/references" && (p.Position == nil || p.Position.Line == nil || p.Position.Character == nil) {
		return false
	}
	uri := canonical(p.Document.URI)
	if _, open := s.open[uri]; !open {
		return false
	}
	lang := sourceLanguage(filePath(uri))
	return lang == "javascript" || lang == "typescript"
}

// Use existing script word hints for scheduling only. A Bloom filter hit
// never proves a reference. Unknown and non-ASCII names retain FIFO order.
func (m *manifest) scriptSearchCost(word string) int {
	if word == "" || len(word) > 128 {
		return -1
	}
	for _, b := range []byte(word) {
		if b >= utf8.RuneSelf {
			return -1
		}
	}
	hash := maphash.String(tsWordSeed, word)
	n := 0
	for _, hint := range m.tsWords {
		if hint.mayContain(hash) {
			n++
		}
	}
	return n
}

func (s *session) queuedSearchCost(f incoming) int {
	var p params
	if json.Unmarshal(f.req.Params, &p) != nil {
		return -1
	}
	return s.scriptReadCost(canonical(p.Document.URI), p.Position)
}

// An existing local binding usually follows import edges. Until the first
// caller scan completes, give such a request one batch in arrival order.
// Compiler checks still run for cases like TypeScript namespace members.
func (s *session) localScriptCost(uri string, at protocol.Position) (int, bool) {
	if _, ok := s.open[uri]; !ok || s.syntax == nil || s.manifest == nil {
		return -1, false
	}
	d := s.syntax.Definition(uri, at)
	if len(d) != 1 || d[0].URI != uri {
		return -1, false
	}
	scan := s.manifest.lastSearch
	if scan == nil || scan.hints == nil || scan.path == "" {
		return -1, true
	}
	return lexical.ECMACallerCount(scan.hints, filePath(uri)), true
}

func (s *session) scriptReadCost(uri string, at protocol.Position) int {
	doc, open := s.open[uri]
	if !open || s.manifest == nil {
		return -1
	}
	offset, ok := protocol.Offset(doc.Text, at)
	if !ok {
		return -1
	}
	path := filePath(uri)
	m := s.manifest
	// A prior answer is cheap to validate. Exact input bytes and the
	// declaration flag are still checked by the provider before reuse.
	for c := m.tsReferences; c != nil; c = c.older {
		if c.active == filepath.ToSlash(path) && protocol.Position(c.at) == at {
			return 0
		}
	}
	// Simple imported functions follow import edges, not all files that
	// happen to contain the spelling. Use the earlier scan if available.
	if n, local := s.localScriptCost(uri, at); local && n >= 0 {
		return n
	}
	return m.scriptSearchCost(tsWordAt(doc.Text, offset))
}

// Do not keep a rare lookup behind hundreds of caller checks for a common
// name. Admit at most half the buffer, with a combined estimate no larger
// than the current search. No recursion and no extra compiler workers.
func (q *interactiveReads) yieldShortReads(s *session, cost int, answer func(incoming)) {
	if q.waiting || q.yielding || len(q.references) == 0 || cost <= tsFileLimit/2 {
		return
	}
	budget := cost
	var short []incoming
	q.references = slices.DeleteFunc(q.references, func(f incoming) bool {
		if len(short) == maxDeferredReferences/2 {
			return false
		}
		next := s.queuedSearchCost(f)
		if next < 0 || next > budget || next > 2*tsFileLimit || 3*next >= 2*cost {
			return false
		}
		budget -= next
		short = append(short, f)
		return true
	})
	if len(short) > 0 {
		q.yielding = true
		defer func() { q.yielding = false }()
		for _, f := range short {
			answer(f)
		}
	}
}
