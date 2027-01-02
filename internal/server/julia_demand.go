package server

import "bytes"

// An owner may be anywhere in the same root: ../shared/file.jl is legal.
// Inspect pending Julia files once for literal include candidates. Parsing
// confirms the actual edges. Reference queries collect spelling candidates
// in the same pass, even if there are many different callers.
func (q *loadQuery) juliaCandidates(path, name string) {
	const marker = "\x00julia-includes"
	related := q.syntax.RelatedFiles(path)
	owners := true
	for key := range q.symbolScans {
		if key.word == marker && related(key.scope) {
			owners = false
			break
		}
	}
	if !owners && name == "" {
		return
	}
	if q.peek == nil {
		q.expand(related)
		return
	}
	q.loadFiles(q.scanCandidates(related, func(_ string, src []byte) bool {
		if name != "" && bytes.Contains(src, []byte(name)) {
			return true
		}
		return owners && bytes.Contains(src, []byte("include")) && bytes.Contains(src, []byte(`.jl"`))
	}))
	// Already loaded buffers maintain their own reverse edges. Adding,
	// removing or invalidating a pending source clears these scan markers.
	if owners {
		q.rememberSymbolScan(symbolScan{scope: path, word: marker})
	}
}
