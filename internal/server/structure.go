package server

import (
	"slices"

	ts "github.com/tree-sitter/go-tree-sitter"

	"github.com/polymorphicat/one-lsp/internal/golang"
	"github.com/polymorphicat/one-lsp/internal/jvm"
	"github.com/polymorphicat/one-lsp/internal/lexical"
	"github.com/polymorphicat/one-lsp/internal/protocol"
	"github.com/polymorphicat/one-lsp/internal/syntax"
)

func (s *session) syntaxInput(uri string) ([]byte, *ts.Language) {
	return s.syntaxSource(filePath(uri), uri, readInput)
}

func (s *session) syntaxSource(path, uri string, read func(string) ([]byte, error)) ([]byte, *ts.Language) {
	grammar, ok := s.inputGrammar(path)
	if !ok {
		return nil, nil
	}
	if d, open := s.open[uri]; open {
		return []byte(d.Text), grammar
	}
	data, err := read(path)
	key, indexed := s.seen[uri]
	if err != nil || (indexed && key != fileKey(path, data)) {
		return nil, nil
	}
	return data, grammar
}

func (s *session) inputGrammar(path string) (*ts.Language, bool) {
	if !s.inScope(path) || !s.accepts(path) || !s.manifest.known(path) {
		return nil, false
	}
	lang := language(path)
	grammar := lexical.Grammar(path)
	if lang == "jvm" {
		grammar = jvm.Grammar(path)
	}
	return grammar, lang == "go" || grammar != nil
}

func (s *session) structure(uri, method string, positions []protocol.Position, opts syntax.FormatOptions) any {
	data, grammar := s.syntaxInput(uri)
	if data == nil {
		return nil
	}
	switch method {
	case "textDocument/formatting":
		if s.canEdit(uri) {
			return golang.Format(string(data))
		}
		return formatSource(filePath(uri), data, grammar, opts)
	case "textDocument/selectionRange":
		return syntax.Selections(data, grammar, positions)
	case "textDocument/foldingRange":
		return syntax.Folds(data, grammar)
	}
	return nil
}

func formatSource(path string, data []byte, grammar *ts.Language, opts syntax.FormatOptions) []protocol.TextEdit {
	if opts.TabSize <= 0 || opts.TabSize > 16 {
		opts = syntax.FormatOptions{TabSize: 4, InsertSpaces: true}
	}

	lang := sourceLanguage(path)
	if lang == "typescript" || lang == "javascript" {
		if edits, ok := formatTypeScript(path, string(data), opts.TabSize, opts.InsertSpaces); ok {
			return edits
		}
	}
	return syntax.Format(data, grammar, lang, opts)
}

func (s *session) highlights(uri string, p protocol.Position) any {
	path := filePath(uri)
	if !s.accepts(path) {
		return nil
	}
	var hits []protocol.Location
	switch language(path) {
	case "go":
		hits = s.goIndex.Highlights(uri, p)
	case "lexical":
		hits = s.syntax.Highlights(s.ctx, uri, p)
	case "jvm":
		hits = s.index.Highlights(uri, p)
	}
	type highlight struct {
		Range protocol.Range `json:"range"`
	}
	out := []highlight{}
	for _, hit := range hits {
		if hit.URI == uri {
			out = append(out, highlight{hit.Range})
		}
	}
	slices.SortFunc(out, func(a, b highlight) int { return protocol.Compare(a.Range.Start, b.Range.Start) })
	return slices.Compact(out)
}

func (s *session) sourceSignature(uri string, at protocol.Position) *syntax.Signature {
	lang := sourceLanguage(filePath(uri))
	switch lang {
	case "ruby", "r", "swift", "sql", "powershell", "perl", "elixir", "haskell", "julia", "clojure":
		return s.declarationSignature(uri, at, lang)
	}
	var defs []protocol.Location
	switch language(filePath(uri)) {
	case "lexical":
		defs = s.syntax.Definition(uri, at)
	case "jvm":
		defs = s.index.Definition(uri, at)
	}
	if len(defs) != 1 {
		return nil
	}
	if sourceLanguage(filePath(uri)) == "dart" {
		return s.syntax.DartSignature(defs[0])
	}
	data, grammar := s.syntaxInput(defs[0].URI)
	if data == nil || grammar == nil {
		return nil
	}
	if sourceLanguage(filePath(uri)) == "python" {
		if sig := s.syntax.PythonConstructor(defs[0]); sig != nil {
			return sig
		}
	}
	sig := syntax.SignatureAt(data, grammar, defs[0].Range.Start)
	if sig != nil && sourceLanguage(filePath(uri)) == "typescript" && !s.staticTSSignature(uri, at, defs[0], sig) {
		return nil
	}
	if sig != nil && sourceLanguage(filePath(uri)) == "python" {
		s.syntax.BindPythonMethod(uri, at, defs[0], sig)
	}
	if sig != nil && len(sig.Parameters) > 0 && sourceLanguage(filePath(uri)) == "zig" && s.syntax.ZigBoundMethod(uri, at) {
		sig.Parameters = sig.Parameters[1:]
	}
	return sig
}

func (s *session) sourceHover(uri string, at protocol.Position) any {
	if sig := s.sourceSignature(uri, at); sig != nil {
		return map[string]any{"contents": map[string]string{"kind": "plaintext", "value": sig.Label}}
	}
	return nil
}

func (s *session) sourceHelp(load *loadQuery, uri string, p protocol.Position) any {
	data, grammar := s.syntaxInput(uri)
	if data == nil || grammar == nil {
		return nil
	}
	var name protocol.Position
	var active, count int
	var ok bool
	lang := sourceLanguage(filePath(uri))
	switch lang {
	case "ruby", "r", "swift", "elixir", "julia":
		name, active, count, ok = syntax.PositionalCall(data, grammar, lang, p)
	case "sql", "powershell", "perl", "haskell", "clojure":
		return nil // These declaration excerpts do not establish argument positions.
	default:
		name, active, ok = syntax.Call(data, grammar, p)
	}
	if !ok && lang == "lua" {
		name, active, ok = syntax.IncompleteLuaCall(data, grammar, p)
	}
	if !ok {
		return nil
	}
	if load != nil {
		s.prepare(load, "textDocument/definition", uri, "", name)
		if load.cancelled() {
			return nil
		}
	}
	sig := s.sourceSignature(uri, name)
	if sig == nil || count > len(sig.Parameters) {
		return nil
	}
	return map[string]any{"signatures": []*syntax.Signature{sig}, "activeSignature": 0, "activeParameter": max(0, min(active, len(sig.Parameters)-1))}
}
