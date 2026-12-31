package server

import "github.com/polymorphicat/one-lsp/internal/syntax"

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
	if s.hierarchicalSymbols && sourceLanguage(path) != "cmake" {
		data, grammar := s.syntaxInput(uri)
		if data != nil && grammar != nil {
			return syntax.Outline(data, grammar, sourceLanguage(path))
		}
	}
	return s.syntax.Symbols(uri, "")
}
