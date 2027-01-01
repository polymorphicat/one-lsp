package server

import (
	"bytes"
	"fmt"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

// File-level module queries have no reliable token. Keep their exhaustive
// path as well as the fallback for unusually long public alias chains.
func (q *loadQuery) rustReferences(path string, at protocol.Position) bool {
	q.load(path)
	def := q.syntax.FollowImport(path, at, q.load)
	if def.URI == "" || def.Range == (protocol.Range{}) {
		return false
	}
	target := filePath(def.URI)
	name := fmt.Sprintf("rust:%v", def.Range)
	if prev := q.lastSearch; prev != nil && prev.ready && prev.path == target && prev.name == name {
		return true
	}
	related := q.syntax.RelatedFiles(target)
	seen := map[string]bool{}
	for pass := 0; pass < 8; pass++ {
		if q.cancelled() {
			return true
		}
		var spellings [][]byte
		for spelling := range q.syntax.RustReferenceNames(def, q.load) {
			if !seen[spelling] {
				seen[spelling] = true
				spellings = append(spellings, []byte(spelling))
			}
		}
		// Many public aliases would make repeated substring searches
		// more expensive than a single exhaustive parse.
		if len(spellings) > 64 {
			return false
		}
		if len(spellings) == 0 {
			q.rememberSearch(&callerSearch{path: target, name: name})
			return true
		}
		candidates := q.scanCandidates(related, func(_ string, data []byte) bool {
			for _, spelling := range spellings {
				if bytes.Contains(data, spelling) {
					return true
				}
			}
			return false
		})
		q.loadFiles(candidates)
	}
	return false
}
