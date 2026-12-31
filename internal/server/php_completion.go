package server

import (
	"regexp"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

// PHP classes need not share their filename. Collect declaration hints once
// for the still-cold files, then load only the names along the receiver chain.
// Comments and strings may produce extra candidates, never a resolved type.
var phpDeclaration = regexp.MustCompile(`(?i)\b(?:class|trait|interface|enum)\b\s*([\w\x80-\x{10ffff}]+|[/#])`)

func (q *loadQuery) phpCompletion(path, text string, at protocol.Position) []protocol.Completion {
	var items []protocol.Completion
	q.withPHPTypes(path, func(load func(string)) {
		items = q.syntax.CompleteWithImports(fileURI(path), text, at, load)
	})
	if items == nil {
		return []protocol.Completion{}
	}
	return items
}

func (q *loadQuery) phpDefinition(path string, at protocol.Position) bool {
	var handled bool
	q.withPHPTypes(path, func(load func(string)) {
		handled = q.syntax.PHPDispatchAt(path, at, load)
	})
	return handled
}

func (q *loadQuery) withPHPTypes(path string, apply func(load func(string))) {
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
					hint := strings.ToLower(string(m[1]))
					search.hints[hint] = append(search.hints[hint], p)
				}
				return false
			}))
		}
		for _, candidate := range search.hints[strings.ToLower(name)] {
			q.load(candidate)
		}
	}
	apply(load)
	if search != nil && search != q.lastSearch {
		q.rememberSearch(search)
	}
}
