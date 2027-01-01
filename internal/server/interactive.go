package server

import "encoding/json"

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
// (especially edits and shutdown) is a barrier. Deferred reads keep FIFO order.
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
	if frame.err != nil || frame.invalid || r.ID == nil || len(r.Params)+len(r.ID) > maxDeferredFrameSize {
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
