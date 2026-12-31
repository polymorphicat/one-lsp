package server

import (
	"regexp"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

// PHP classes need not share their filename. Collect declaration hints once
// for the still-cold files, then load only the names along the receiver chain.
// Comments and strings may produce extra candidates, never a resolved type.
var phpDeclaration = regexp.MustCompile(`(?i)\b(?:class|trait|interface|enum)\b\s*([\w\x80-\x{10ffff}]+|[/#])`)

func (q *loadQuery) phpCompletion(path, text string, at protocol.Position) []protocol.Completion {
	const key = "\x00phpTypes"
	related := q.syntax.RelatedFiles(path)
	search := q.lastSearch
	if search != nil && (search.name != key || !related(search.path)) {
		search = nil
	}
	load := func(name string) {
		if q.cancelled() || q.loaded == len(q.files) {
			return
		}
		if q.peek == nil {
			q.expand(related)
			return
		}
		if search == nil {
			search = &callerSearch{path: path, name: key, hints: make(map[string][]string)}
			q.loadFiles(q.scanCandidates(related, func(p string, data []byte) bool {
				matches := phpDeclaration.FindAllSubmatch(data, 257)
				if len(matches) > 256 {
					return true
				}
				for _, m := range matches {
					// A comment between keyword and type requires the parser.
					if m[1][0] == '/' || m[1][0] == '#' {
						return true
					}
					hint := string(m[1])
					search.hints[hint] = append(search.hints[hint], p)
				}
				return false
			}))
		}
		for _, candidate := range search.hints[name] {
			q.load(candidate)
		}
	}
	items := q.syntax.CompleteWithImports(fileURI(path), text, at, load)
	if search != nil && search != q.lastSearch {
		q.rememberSearch(search)
	}
	if items == nil {
		return []protocol.Completion{}
	}
	return items
}
