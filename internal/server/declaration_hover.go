package server

import (
	"github.com/polymorphicat/one-lsp/internal/protocol"
	"github.com/polymorphicat/one-lsp/internal/syntax"
)

// A declaration excerpt is useful even when we cannot identify argument
// positions for signature help. Use the same scoped, version-checked reader
// on both sides of the binding, including for unopened files.
func (s *session) declarationSignature(uri string, at protocol.Position, lang string) *syntax.Signature {
	path := filePath(uri)
	data, grammar := s.syntaxInput(uri)
	if data == nil || s.syntax.Partial(uri) {
		return nil
	}
	if _, ok := protocol.Offset(string(data), at); !ok {
		return nil
	}
	var defs []protocol.Location
	if lang == "haskell" {
		defs = s.syntax.HaskellDeclaration(uri, at)
	} else {
		defs = s.syntax.Definition(uri, at)
	}
	if len(defs) != 1 {
		return nil
	}
	def := defs[0]
	// The Elixir index groups clauses by name and arity. Its definition
	// points to the first clause even when there are several patterns.
	if lang == "elixir" && len(s.syntax.ElixirImplementation(uri, at)) != 1 {
		return nil
	}
	if def.URI != uri {
		target := filePath(def.URI)
		root := containingRoot(s.roots, path)
		if root == "" || containingRoot(s.roots, target) != root || sourceLanguage(target) != lang || s.syntax.Partial(def.URI) {
			return nil
		}
		data, grammar = s.syntaxInput(def.URI)
	}
	return syntax.DeclarationSignature(data, grammar, lang, def.Range)
}
