package server

import (
	"slices"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	"github.com/polymorphicat/one-lsp/internal/syntax"
)

// The flat and hierarchical LSP responses have different range semantics.
// Never pass an identifier's location off as its declaration's body.
func (s *session) documentSymbols(uri string) any {
	path := filePath(uri)
	if language(path) != "lexical" {
		if s.hierarchicalSymbols {
			return s.engine(uri).DocumentSymbols(uri)
		}
		return s.engine(uri).Symbols(uri, "")
	}
	lang := sourceLanguage(path)
	switch lang {
	case "cmake", "haskell", "perl":
		// Multiple equations or an unbraced package can span separate
		// statements. Keep the indexed locations and container names.
		return s.syntax.Symbols(uri, "")
	case "ruby", "r", "swift", "powershell", "sql", "elixir", "clojure", "julia":
		indexed := s.syntax.Symbols(uri, "")
		if s.hierarchicalSymbols && len(indexed) != 0 {
			data, grammar := s.syntaxInput(uri)
			if tree, ok := syntax.IndexedOutline(data, grammar, lang, indexed); ok {
				return tree
			}
		}
		return indexed
	}
	if s.hierarchicalSymbols || lang == "typescript" || lang == "javascript" {
		data, grammar := s.syntaxInput(uri)
		if data != nil && grammar != nil {
			tree := syntax.Outline(data, grammar, lang)
			if s.hierarchicalSymbols {
				return tree
			}
			return flatScriptSymbols(uri, s.syntax.Symbols(uri, ""), tree)
		}
	}
	return s.syntax.Symbols(uri, "")
}

// The workspace index deliberately omits local bindings. Add them only to
// this document, preserving indexed member kinds and container names. The
// token range, not the spelling, distinguishes same-named declarations.
func flatScriptSymbols(uri string, indexed []protocol.SymbolInfo, tree []*protocol.DocumentSymbol) []protocol.SymbolInfo {
	seen := make(map[protocol.Range]bool, len(indexed))
	for _, symbol := range indexed {
		seen[symbol.Location.Range] = true
	}
	result := indexed
	var walk func(string, []*protocol.DocumentSymbol)
	walk = func(container string, nodes []*protocol.DocumentSymbol) {
		for _, node := range nodes {
			if !seen[node.Selection] {
				result = append(result, protocol.SymbolInfo{
					Name: node.Name, Kind: node.Kind, Container: container,
					Location: protocol.Location{URI: uri, Range: node.Selection},
				})
				seen[node.Selection] = true
			}
			walk(node.Name, node.Children)
		}
	}
	walk("", tree)
	if len(result) > len(indexed) {
		slices.SortStableFunc(result, func(a, b protocol.SymbolInfo) int {
			return protocol.Compare(a.Location.Range.Start, b.Location.Range.Start)
		})
	}
	return result
}
