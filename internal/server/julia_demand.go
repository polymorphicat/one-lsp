package server

import (
	"bytes"
	"path/filepath"
)

// A literal include can give an otherwise independent file its global
// scope. Inspect only Julia sources in the caller's ancestor directories.
// The text check selects candidates. Only the parser can certify an edge.
func (q *loadQuery) juliaOwners(path string) {
	key := symbolScan{scope: path, word: "\x00julia-include"}
	if q.symbolScans[key] {
		return
	}
	related := q.syntax.RelatedFiles(path)
	base := []byte(filepath.Base(path))
	for dir := filepath.Dir(path); ; dir = filepath.Dir(dir) {
		for _, candidate := range q.dirs[dir] {
			if q.cancelled() {
				return
			}
			if !q.pending(candidate) || !related(candidate) {
				continue
			}
			if q.peek != nil {
				data, err := q.peek(candidate)
				if err == nil && (!bytes.Contains(data, []byte("include")) || !bytes.Contains(data, base)) {
					continue
				}
			}
			q.load(candidate)
		}
		if filepath.Dir(dir) == dir {
			break
		}
	}
	q.rememberSymbolScan(key)
}
