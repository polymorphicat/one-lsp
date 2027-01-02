package server

import (
	"context"

	"github.com/polymorphicat/one-lsp/internal/lexical"
	"github.com/polymorphicat/one-lsp/internal/protocol"
)

// Share language-specific bindings without giving a review session access
// to the workspace. Lazy reads use the caller's revision and load plan.
func sourceLocations(ctx context.Context, idx *lexical.Index, load *loadQuery, method, uri string, at protocol.Position) ([]protocol.Location, bool) {
	path := filePath(uri)
	lang := sourceLanguage(path)
	if method != "textDocument/typeDefinition" && method != "textDocument/implementation" {
		if lang == "haskell" && method == "textDocument/declaration" {
			return idx.HaskellDeclaration(uri, at), true
		}
		if lang == "python" && (method == "textDocument/definition" || method == "textDocument/declaration") {
			resolve := idx.PythonDefinition
			if method == "textDocument/declaration" {
				resolve = idx.PythonDeclaration
			}
			if hits := resolve(uri, at, load.sourceReader()); hits != nil {
				return hits, true
			}
			return []protocol.Location{}, true
		}
		return nil, false
	}
	read := load.sourceReader()
	switch lang {
	case "lua":
		switch method {
		case "textDocument/typeDefinition":
			return idx.LuaTypeDefinition(uri, at, read), true
		case "textDocument/implementation":
			return idx.LuaImplementations(ctx, uri, at), true
		}
	case "python":
		var candidates func(string)
		if load != nil {
			candidates = func(name string) { load.pythonImplementations(path, name) }
		}
		switch method {
		case "textDocument/typeDefinition":
			return idx.PythonTypeDefinition(uri, at, read), true
		case "textDocument/implementation":
			return idx.PythonImplementations(ctx, uri, at, read, candidates), true
		}
	case "dart":
		if method == "textDocument/implementation" {
			return idx.DartImplementations(ctx, uri, at, read, load.dartSubtypes), true
		}
		return idx.DartTypeDefinition(uri, at, read), true
	case "php":
		switch method {
		case "textDocument/typeDefinition":
			if load == nil {
				return idx.PHPTypeDefinition(uri, at, nil), true
			}
			var sites []protocol.Location
			load.withPHPTypes(path, func(resolve func(string)) {
				sites = idx.PHPTypeDefinition(uri, at, resolve)
			})
			return sites, true
		case "textDocument/implementation":
			return idx.PHPImplementations(ctx, uri, at), true
		}
	case "swift":
		return idx.SwiftNavigation(uri, at, method == "textDocument/implementation", func(name string) {
			if load != nil {
				load.namespaceSuppliers(path, []string{name})
			}
		}), true
	case "zig":
		return idx.ZigNavigation(uri, at, method == "textDocument/implementation", read), true
	case "csharp":
		switch method {
		case "textDocument/typeDefinition":
			var suppliers func([]string)
			if load != nil {
				load.load(path)
				suppliers = func(names []string) { load.namespaceSuppliers(path, names) }
			}
			return idx.CSharpTypeDefinition(uri, at, suppliers), true
		case "textDocument/implementation":
			// Follow the names discovered on each pass. Bound cold scans for
			// deep hierarchies by loading the remaining C# files in this root.
			for pass := 0; load != nil && load.loaded < len(load.files); pass++ {
				if pass == 4 {
					load.lexicalReferences(path)
					break
				}
				before := load.loaded
				load.namespaceSuppliers(path, idx.CSharpImplementationInputs(path, at))
				if load.loaded == before {
					break
				}
			}
			return idx.CSharpImplementations(ctx, uri, at), true
		}
	}
	if method == "textDocument/implementation" {
		return lexicalImplementation(idx, lang, uri, at)
	}
	return nil, false
}

// These languages resolve a body directly from the caller's loaded scope.
// No file reads, type hierarchy scans or fallback guesses are needed.
func lexicalImplementation(idx *lexical.Index, lang, uri string, at protocol.Position) ([]protocol.Location, bool) {
	switch lang {
	case "clojure":
		return idx.ClojureImplementation(uri, at), true
	case "elixir":
		return idx.ElixirImplementation(uri, at), true
	case "haskell":
		return idx.HaskellImplementation(uri, at), true
	case "julia":
		return idx.JuliaImplementation(uri, at), true
	case "perl":
		return idx.PerlImplementation(uri, at), true
	case "powershell":
		return idx.PowerShellImplementation(uri, at), true
	case "r":
		return idx.RImplementation(uri, at), true
	case "ruby":
		return idx.RubyImplementation(uri, at), true
	case "shellscript":
		return idx.ShellImplementation(uri, at), true
	}
	return nil, false
}

func (q *loadQuery) sourceReader() func(string) {
	if q == nil {
		return nil
	}
	return q.load
}
