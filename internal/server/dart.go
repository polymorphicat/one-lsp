package server

import (
	"bytes"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

// Neither Dart import prefixes nor export filters change the declaration's
// final token. A byte hit only selects a caller. Its receiver and imports
// still have to resolve to this revision's exact declaration.
func (q *loadQuery) dartReferences(path string, at protocol.Position) bool {
	q.load(path)
	def := q.syntax.FollowImport(path, at, q.load)
	target := filePath(def.URI)
	if target == "" || def.Range == (protocol.Range{}) {
		return false
	}
	name := q.syntax.LookupName(target, def.Range.Start)
	if name == "" {
		return false
	}
	// Keep substrings for interpolation (e.g. "$value") and dollar-prefixed identifiers.
	q.callerCandidates(symbolScan{scope: target, word: name}, q.syntax.RelatedFiles(path), bytes.Contains)
	q.syntax.DartCallers(q.ctx, path, name, q.load)
	return true
}

// A descendant can name only an intermediate class or an imported alias.
// Use inheritance keywords to shortlist unopened files, then let lexical
// resolution verify every edge and follow imports through the manifest.
func (q *loadQuery) dartSubtypes(path string) bool {
	if q == nil {
		return true
	}
	if q.loaded < len(q.files) {
		related := q.syntax.RelatedFiles(path)
		if q.peek == nil {
			q.expand(related)
		} else {
			q.loadFiles(q.scanCandidates(related, func(_ string, data []byte) bool {
				return bytes.Contains(data, []byte("extends")) || bytes.Contains(data, []byte("implements")) || bytes.Contains(data, []byte("with"))
			}))
		}
	}
	return !q.cancelled() && q.failed == 0
}
