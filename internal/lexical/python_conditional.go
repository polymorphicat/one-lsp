package lexical

import (
	"slices"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	ts "github.com/tree-sitter/go-tree-sitter"
)

// Both arms of a module-level optional import can supply an exported name.
// Save only bindings from the same try statement. A later unconditional
// import has its own span and therefore replaces the pair.
func (b *builder) pyFallbackImport(stmt *ts.Node, earlier binding, current protocol.Range) {
	block := stmt.Parent()
	if block == nil || block.Kind() != "block" {
		return
	}
	handler := block.Parent()
	if handler == nil || handler.Kind() != "except_clause" {
		return
	}
	switch b.text(handler.ChildByFieldName("value")) {
	case "ImportError", "ModuleNotFoundError":
	default:
		return
	}
	attempt := handler.Parent()
	if attempt == nil || attempt.Kind() != "try_statement" || attempt.HasError() ||
		attempt.NamedChildCount() != 2 || attempt.Parent() == nil || attempt.Parent().Kind() != "module" {
		return
	}
	body := attempt.ChildByFieldName("body")
	if body == nil || !b.span(body).Contains(earlier.span.Start) {
		return
	}
	if b.py.primary == nil {
		b.py.primary = make(map[protocol.Range]binding)
	}
	b.py.primary[current] = earlier
}

// Resolve each in-workspace declaration independently. A local definition
// remains navigable even if the optional dependency is external. Neither
// branch establishes which dependency a running Python process has loaded.
func (q *pyLookup) exportChoices(f *file, preferred, fallback binding) {
	if q.destinations == nil {
		return
	}
	for _, candidate := range []binding{preferred, fallback} {
		d := q.resolve(f, candidate)
		if d.file == nil || d.file.partial || d.span == (protocol.Range{}) {
			continue
		}
		site := protocol.Location{URI: d.file.uri, Range: d.span}
		if !slices.Contains(q.destinations, site) {
			q.destinations = append(q.destinations, site)
		}
	}
}
