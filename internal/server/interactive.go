package server

import (
	"encoding/json"
	"hash/maphash"
	"slices"
	"unicode/utf8"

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
// (especially edits and shutdown) is a barrier. Deferred reads keep FIFO order within a cost class.
const (
	maxInterleavedDefinitions = 12
	maxDeferredReferences     = 8
	maxDeferredFrameSize      = 8 << 10
)

type interactiveReads struct {
	messages   <-chan incoming
	pending    *incoming
	references []incoming
	remaining  int
	yielding   bool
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

func (q *interactiveReads) next(s *session) (incoming, bool) {
	if q.pending != nil || q.remaining <= 0 {
		return incoming{}, false
	}
	for {
		select {
		case frame := <-q.messages:
			if s.openScriptRead(frame) {
				if frame.req.Method == "textDocument/definition" {
					q.remaining--
					return frame, true
				}
				if len(q.references) < maxDeferredReferences {
					q.references = append(q.references, frame)
					continue
				}
			}
			q.pending = &frame
			return incoming{}, false
		default:
			return incoming{}, false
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
	text := s.open[canonical(p.Document.URI)].Text
	at, ok := protocol.Offset(text, p.Position)
	if !ok {
		return -1
	}
	return s.manifest.scriptSearchCost(tsWordAt(text, at))
}

// Do not keep a rare lookup behind hundreds of caller checks for a common
// name. Only admit already buffered reads, at most two, with no recursive
// yielding or extra compiler workers. All answers use the regular checker.
func (q *interactiveReads) yieldShortReads(s *session, word string, answer func(incoming)) {
	if q.yielding || len(q.references) == 0 {
		return
	}
	cost := s.manifest.scriptSearchCost(word)
	if cost <= tsFileLimit {
		return
	}
	var short []incoming
	q.references = slices.DeleteFunc(q.references, func(f incoming) bool {
		if len(short) == 2 {
			return false
		}
		next := s.queuedSearchCost(f)
		if next < 0 || 3*next >= 2*cost {
			return false
		}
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
