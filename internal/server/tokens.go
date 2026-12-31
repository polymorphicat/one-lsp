package server

import (
	"slices"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

// Index by SymbolKind. A declaration can change category after an edit,
// so the legend is constant across documents, workspaces and reconnects.
var tokenTypes = []string{"class", "method", "property", "enum", "interface", "function", "variable", "enumMember", "struct", "typeParameter"}
var tokenKind = map[int]uint32{
	5: 0, 6: 1, 7: 2, 8: 2, 9: 1, 10: 3, 11: 4, 12: 5, 13: 6, 14: 6, 22: 7, 23: 8, 26: 9,
}

func tokenProvider() any {
	return map[string]any{
		"legend": map[string]any{"tokenTypes": tokenTypes, "tokenModifiers": []string{"declaration", "readonly"}},
		"full":   true,
	}
}

// Use the declaration selections already held in the current session. A
// highlight refresh must not force type checking or traversal of dependencies.
func (s *session) semanticTokens(uri string) any {
	path := filePath(uri)
	var symbols []protocol.SymbolInfo
	if s.accepts(path) && s.inScope(path) && s.manifest.known(path) {
		switch language(path) {
		case "lexical":
			symbols = s.syntax.Symbols(uri, "")
		case "go", "jvm":
			symbols = s.engine(uri).Symbols(uri, "")
		}
	}
	slices.SortStableFunc(symbols, func(a, b protocol.SymbolInfo) int {
		return protocol.Compare(a.Location.Range.Start, b.Location.Range.Start)
	})
	data := make([]uint32, 0, len(symbols)*5)
	var previous protocol.Range
	for _, sym := range symbols {
		r := sym.Location.Range
		kind, ok := tokenKind[sym.Kind]
		if !ok || r.Start.Line != r.End.Line || r.End.Character <= r.Start.Character || protocol.Compare(r.Start, previous.End) < 0 {
			continue
		}
		deltaLine := r.Start.Line - previous.Start.Line
		column := r.Start.Character
		if deltaLine == 0 {
			column -= previous.Start.Character
		}
		modifiers := uint32(1)
		if sym.Kind == 14 {
			modifiers |= 2
		}
		data = append(data, deltaLine, column, r.End.Character-r.Start.Character, kind, modifiers)
		previous = r
	}
	return map[string]any{"data": data}
}
