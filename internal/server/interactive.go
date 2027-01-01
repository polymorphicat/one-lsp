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

// Only the next frame can overtake a long reference request. Never skip
// over an edit, an open/close, a different request, or a protocol error.
// Holding one frame preserves reader backpressure and all change ordering.
const maxInterleavedDefinitions = 12

type interactiveReads struct {
	messages  <-chan incoming
	pending   *incoming
	remaining int
}

func (q *interactiveReads) next(s *session) (incoming, bool) {
	if q.pending != nil || q.remaining <= 0 {
		return incoming{}, false
	}
	select {
	case frame := <-q.messages:
		if s.openScriptDefinition(frame) {
			q.remaining--
			return frame, true
		}
		q.pending = &frame
	default:
	}
	return incoming{}, false
}

func (s *session) openScriptDefinition(frame incoming) bool {
	if frame.err != nil || frame.invalid || frame.req.ID == nil || frame.req.Method != "textDocument/definition" {
		return false
	}
	var p struct {
		Document struct {
			URI string `json:"uri"`
		} `json:"textDocument"`
	}
	if json.Unmarshal(frame.req.Params, &p) != nil {
		return false
	}
	uri := canonical(p.Document.URI)
	if _, open := s.open[uri]; !open {
		return false
	}
	lang := sourceLanguage(filePath(uri))
	return lang == "javascript" || lang == "typescript"
}
