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
	q.loadFiles(q.scanCandidates(q.syntax.RelatedFiles(path), func(_ string, data []byte) bool {
		return bytes.Contains(data, []byte(name))
	}))
	q.syntax.DartCallers(q.ctx, path, name, q.load)
	return true
}
