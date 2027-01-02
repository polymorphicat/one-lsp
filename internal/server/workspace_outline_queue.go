package server

import (
	"encoding/json"
	"slices"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

// Outlines reconstruct the tree from the open buffer. Bound the total input
// which may pass a workspace search in one turn, even on a full inbox.
const maxQueuedOutlineBytes = 64 << 10

// A request ID must be a string or an LSP integer. Notifications and
// invalid numeric IDs must not be reordered ahead of a valid frame.
func outlineRequestID(id json.RawMessage) bool {
	if len(id) == 0 {
		return false
	}
	if id[0] == '"' {
		return json.Valid(id)
	}
	var value *int32
	return json.Unmarshal(id, &value) == nil && value != nil
}

// Only consider a contiguous group of small, ordinary symbol requests.
// Unknown frames, progress streams and all mutations remain FIFO barriers.
func plainSymbolFrame(f incoming) (string, bool) {
	r := f.req
	var p struct {
		params
		PartialResultToken json.RawMessage `json:"partialResultToken"`
	}
	if f.taken != nil || f.err != nil || f.invalid || len(r.Params)+len(r.ID) > maxDeferredFrameSize ||
		!outlineRequestID(r.ID) ||
		f.ctx != nil && f.ctx.Err() != nil ||
		(r.Method != "workspace/symbol" && r.Method != "textDocument/documentSymbol") ||
		json.Unmarshal(r.Params, &p) != nil || len(p.WorkDoneToken) != 0 || len(p.PartialResultToken) != 0 {
		return "", false
	}
	if r.Method == "workspace/symbol" {
		return p.Query, p.Query != ""
	}
	return p.Document.URI, p.Document.URI != ""
}

func (s *session) openOutlineSize(raw string) (int, bool) {
	uri := canonical(raw)
	doc, ok := s.open[uri]
	if !ok || doc.parseState != protocol.Parsed {
		return 0, false
	}
	path := filePath(uri)
	lang := sourceLanguage(path)
	if (lang != "typescript" && lang != "javascript") || s.manifest.files[path] != protocol.Parsed {
		return 0, false
	}
	grammar, allowed := s.inputGrammar(path)
	return len(doc.Text), allowed && grammar != nil
}

// This runs only on receipt from the live inbox. A workspace search can
// expand many pending files synchronously. Give already-buffered outlines
// of small open scripts a turn before that work. Both groups stay in
// arrival order, and every frame passes through normal session dispatch.
// No extra read, worker, timer or wait for a future frame is needed.
func (q *interactiveReads) beforeWorkspaceSearch(s *session, first incoming) incoming {
	n := min(len(q.messages), maxDeferredReferences-1)
	if n == 0 || len(q.references) != 0 || q.pending != nil || q.waiting || q.yielding ||
		!s.initialized || s.shutdown || !s.hierarchicalSymbols ||
		!s.manifest.lazy() || len(s.manifest.files)-s.manifest.loaded < 32 ||
		s.sources.done != nil || s.rust.PendingClose() != nil ||
		first.req.Method != "workspace/symbol" {
		return first
	}
	word, ok := plainSymbolFrame(first)
	if !ok || s.manifest.symbolScans[symbolScan{word: strings.ToLower(word)}] {
		return first
	}

	// Reuse the deferred search FIFO. This window is only opened when
	// empty and cannot include reference or definition requests.
	q.references = append(q.references, first)
	outlines, remaining := 0, maxQueuedOutlineBytes
	for range n {
		// The session loop is the sole receiver. Consume only the prefix
		// present when the window opened.
		f := <-q.messages
		value, ok := plainSymbolFrame(f)
		if ok {
			if f.req.Method == "workspace/symbol" {
				q.references = append(q.references, f)
				continue
			}
			if f.req.Method == "textDocument/documentSymbol" {
				if size, ready := s.openOutlineSize(value); ready && size <= remaining {
					q.references = slices.Insert(q.references, outlines, f)
					outlines++
					remaining -= size
					continue
				}
			}
		}
		q.pending = &f
		break
	}
	next, _ := q.queued()
	return next
}
