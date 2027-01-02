package server

import (
	"encoding/json"
	"slices"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/lexical"
	"github.com/polymorphicat/one-lsp/internal/protocol"
	"github.com/polymorphicat/one-lsp/internal/rust"
)

// A query shares one load plan across all providers, including fallback
// searches. Snapshot reads have a separate entry point and reader.
func (s *session) query(req request, p params) (any, *rpcError) {
	uri := p.Document.URI
	if s.rust.PendingClose() != nil && strings.HasSuffix(uri, ".rs") {
		defer s.finishClosedRustQuery(filePath(uri))
	}
	if req.Method == "textDocument/completion" && p.Context.TriggerKind == 2 && !s.validCompletionTrigger(uri, p.Position, p.Context.TriggerCharacter) {
		return []protocol.Completion{}, nil
	}
	// Let a directly bound symbol make progress before dispatching more
	// compiler work. Long import walks yield at their own batch boundaries.
	if req.Method == "textDocument/references" && s.betweenBatches != nil {
		switch sourceLanguage(filePath(uri)) {
		case "typescript", "javascript":
			if cost, local := s.localScriptCost(uri, p.Position); s.manifest.lazy() && local && cost <= scriptCallerBatch {
				break
			}
			s.startTSReferenceSearch(uri, p.Position)
			s.betweenBatches()
			if s.beforeLongSearch != nil {
				s.beforeLongSearch(uri, p.Position)
			}
		}
	}
	navigation := s.syntax
	if len(s.roots) > 1 && (req.Method == "textDocument/definition" || req.Method == "textDocument/references") && lexical.Family(filePath(uri)) == "ecma" {
		navigation = s.syntax.ECMANavigation()
	}
	var load *loadQuery
	if s.manifest.lazy() {
		load = &loadQuery{
			work: workDone{token: p.WorkDoneToken, send: s.onWork}, ctx: s.ctx, manifest: s.manifest,
			goIndex: s.goIndex, jvm: s.index, syntax: navigation, betweenBatches: s.betweenBatches,
			symbolQuery: p.Query, peek: candidateReader(), newPeek: candidateReader,
			read: func(path string) { s.reload(fileURI(path)) }, progress: s.progress,
		}
		defer load.finish(s.cache.Flush)
		s.prepare(load, req.Method, uri, p.Item.URI, p.Position)
		if load.cancelled() {
			return nil, requestCancelled()
		}
	}
	if uri != "" && language(filePath(uri)) == "lexical" {
		if result, ok := s.lexicalQuery(req.Method, uri, p, load, navigation); ok {
			return result, nil
		}
	}
	switch req.Method {
	case "textDocument/semanticTokens/full":
		return s.semanticTokens(uri), nil
	case "textDocument/inlayHint":
		return nil, nil // Registered across the client's document selectors.
	case "textDocument/documentHighlight":
		return s.highlights(uri, p.Position), nil
	case "textDocument/selectionRange", "textDocument/foldingRange", "textDocument/formatting":
		if len(p.Positions) > 512 {
			return nil, &rpcError{-32602, "too many positions"}
		}
		return s.structure(uri, req.Method, p.Positions, p.Formatting), nil
	case "textDocument/declaration":
		path := filePath(uri)
		if !s.accepts(path) || !s.inScope(path) {
			return nil, nil
		}
		switch sourceLanguage(path) {
		case "c":
			return s.syntax.Declaration(uri, p.Position), nil
		case "go", "java", "kotlin", "scala", "groovy", "maven", "gradle":
			return s.sourceDefinition(req.ID, uri, p, load)
		default:
			if sameDeclaration(sourceLanguage(path)) {
				return s.syntax.Definition(uri, p.Position), nil
			}
		}
		return nil, nil
	case "textDocument/typeDefinition":
		if s.canEdit(uri) {
			return s.goIndex.TypeDefinition(uri, p.Position), nil
		}
		if language(filePath(uri)) == "jvm" && s.accepts(filePath(uri)) {
			return s.index.TypeDefinition(uri, p.Position), nil
		}
		return nil, nil
	case "textDocument/signatureHelp":
		if s.canEdit(uri) {
			return s.goIndex.SignatureHelp(uri, p.Position), nil
		}
		return s.sourceHelp(load, uri, p.Position), nil
	case "textDocument/codeAction":
		return s.codeActions(uri, p.Context.Only, load), nil
	case "oneLsp/setGoBuild":
		if p.BuildOptions == nil {
			return nil, &rpcError{-32602, "missing goBuild"}
		}
		return s.configureGo(*p.BuildOptions)
	case "oneLsp/impact":
		return s.impact(uri, p.Position)
	case "textDocument/prepareRename":
		return s.prepareRename(uri, p.Position), nil
	case "textDocument/rename":
		return s.rename(uri, p)
	case "textDocument/diagnostic":
		return s.diagnostic(uri, p), nil
	case "oneLsp/status":
		info := s.status(uri)
		if p.IncludeMemory {
			var rss uint64
			if info.MemoryKind == "rss" {
				rss = info.MemoryBytes
			}
			sample := processMemory(rss, info.RustHeapBytes)
			info.ProcessMemory = &sample
			checks := s.goIndex.CheckMemory()
			info.GoCheckMemory = &checks
		}
		return info, nil
	case "oneLsp/readClass":
		if text, ok := s.index.ReadClass(p.URI); ok {
			return text, nil
		}
		return nil, &rpcError{-32602, "class not on workspace classpath"}
	case "oneLsp/reloadClasspath":
		s.runRoots(s.roots, s.reloadClasspath)
		return s.reports, nil
	case "oneLsp/classpath":
		if load != nil {
			s.ensureClasspath(load, "")
		}
		return s.reports, nil
	}
	return s.navigation(req, p, load)
}

func (s *session) navigation(req request, p params, load *loadQuery) (any, *rpcError) {
	uri := p.Document.URI
	switch req.Method {
	case "oneLsp/rpc":
		return s.graph.Report(), nil
	case "oneLsp/previewRPCBindings":
		return s.graph.Preview(p.URI), nil
	case "oneLsp/rpcTarget":
		if l := s.graph.At(uri, p.Position); l != nil && l.Handler != nil {
			return []protocol.Location{l.Location()}, nil
		}
		return []protocol.Location{}, nil
	case "textDocument/codeLens":
		return s.graph.Lenses(uri), nil
	case "textDocument/prepareCallHierarchy":
		if l := s.graph.At(uri, p.Position); l != nil && l.Marker(p.Position) && l.Handler != nil {
			return []protocol.CallItem{*l.Handler}, nil
		}
		return s.engine(uri).PrepareCalls(uri, p.Position), nil
	case "callHierarchy/incomingCalls", "callHierarchy/outgoingCalls":
		p.Item.URI = canonical(p.Item.URI)
		incoming := req.Method == "callHierarchy/incomingCalls"
		return s.graph.Calls(p.Item, incoming, s.engine(p.Item.URI).Calls(p.Item, incoming)), nil
	case "textDocument/implementation":
		if l := s.graph.At(uri, p.Position); l != nil && l.Handler != nil {
			return []protocol.Location{l.Location()}, nil
		}
		return s.engine(uri).Implementations(uri, p.Position), nil
	case "textDocument/definition":
		return s.definition(req.ID, uri, p, load)
	case "textDocument/references":
		refs := s.engine(uri).References(uri, p.Position, p.Context.IncludeDeclaration)
		return s.graph.References(uri, p.Position, p.Context.IncludeDeclaration, refs), nil
	case "textDocument/hover":
		l := s.graph.At(uri, p.Position)
		if l != nil && l.Marker(p.Position) {
			return l.Hover(p.Position, nil), nil
		}
		h := s.engine(uri).Hover(uri, p.Position)
		if l != nil {
			return l.Hover(p.Position, h), nil
		}
		return h, nil
	case "textDocument/completion":
		return s.completions(uri, p.Position, load), nil
	case "textDocument/documentSymbol":
		return s.documentSymbols(uri), nil
	case "workspace/symbol":
		symbols := append(s.index.Symbols("", p.Query), s.goIndex.Symbols("", p.Query)...)
		symbols = append(symbols, s.syntax.Symbols("", p.Query)...)
		prioritizeSymbolNames(symbols, p.Query)
		return symbols, nil
	default:
		return nil, &rpcError{-32601, "method not found"}
	}
}

// Short queries can yield thousands of substrings. Put exact names first
// across all providers, retaining every overload and source order within
// each tier. An empty query keeps the original workspace outline.
func prioritizeSymbolNames(items []protocol.SymbolInfo, query string) {
	if query == "" {
		return
	}
	rank := func(name string) int {
		if name == query {
			return 0
		}
		if strings.EqualFold(name, query) {
			return 1
		}
		return 2
	}
	slices.SortStableFunc(items, func(a, b protocol.SymbolInfo) int {
		return rank(a.Name) - rank(b.Name)
	})
}

func (s *session) definition(id json.RawMessage, uri string, p params, load *loadQuery) (any, *rpcError) {
	if l := s.graph.At(uri, p.Position); l != nil && l.Marker(p.Position) {
		if l.Handler == nil {
			return []protocol.Location{}, nil
		}
		return []protocol.Location{l.Location()}, nil
	}
	return s.sourceDefinition(id, uri, p, load)
}

// A declaration follows the source binding, including its library sources.
// Only a definition request may select an explicit RPC jump instead.
func (s *session) sourceDefinition(id json.RawMessage, uri string, p params, load *loadQuery) (any, *rpcError) {
	var defs []protocol.Location
	if language(filePath(uri)) == "jvm" {
		defs = load.jvmDefinition(s.index, uri, p.Position, readInput)
		if load != nil && load.cancelled() {
			return nil, requestCancelled()
		}
	} else {
		defs = s.engine(uri).Definition(uri, p.Position)
	}
	if s.queueSource(id, uri, p.Position, defs) {
		if load != nil {
			load.started = false
			s.cache.Flush()
		}
		return pendingDefinition{}, nil
	}
	return defs, nil
}

func (s *session) completions(uri string, at protocol.Position, load *loadQuery) []protocol.Completion {
	path := filePath(uri)
	doc, open := s.open[uri]
	text := doc.Text
	if !open && language(path) == "jvm" {
		// Avoid mixing the old index with newer, unobserved disk contents.
		data, _ := s.syntaxInput(uri)
		if data == nil {
			return []protocol.Completion{}
		}
		text = string(data)
	}
	if s.canEdit(uri) {
		return s.goIndex.CompleteWithImports(uri, text, at, load.goImportLoader())
	}
	items := s.engine(uri).Complete(uri, text, at)
	if language(path) == "go" {
		items = slices.DeleteFunc(items, func(item protocol.Completion) bool { return len(item.AdditionalTextEdits) > 0 })
	}
	return items
}

func (s *session) lexicalQuery(method, uri string, p params, load *loadQuery, navigation *lexical.Index) (any, bool) {
	path := filePath(uri)
	lang := sourceLanguage(path)
	if (lang == "typescript" || lang == "javascript") && s.accepts(path) && s.manifest.known(path) {
		if !s.inScope(path) {
			if sites, ok := s.buildImport(method, uri, p); ok {
				return sites, true
			}
		} else if result, ok := s.scriptQuery(method, uri, p.Position, load); ok {
			return result, true
		} else if result, ok := s.tsMemberQuery(method, uri, p, navigation); ok {
			return result, true
		}
	}
	if (lang == "c" || lang == "cpp") && method == "textDocument/typeDefinition" && s.accepts(path) && s.inScope(path) {
		return s.syntax.NativeTypeDefinition(s.ctx, uri, p.Position, s.typeView().read), true
	}
	if lang == "c" && (method == "textDocument/definition" || method == "textDocument/implementation") && s.accepts(path) && s.inScope(path) {
		if body, ok := s.syntax.CBody(s.ctx, uri, p.Position, load.cBodies); ok {
			return []protocol.Location{body}, true
		}
	}
	if (lang == "cpp" || strings.HasSuffix(path, ".h")) && s.accepts(path) && s.inScope(path) {
		if method == "textDocument/completion" {
			if items, ok := s.syntax.CPPComplete(s.ctx, uri, p.Position, s.typeView().read, &s.manifest.lastCPP); ok {
				return items, true
			}
		}
		if r, ok := s.syntax.CPPQuery(s.ctx, uri, p.Position, method, p.Context.IncludeDeclaration, s.typeView().read, load.cppSearch); ok {
			if method == "textDocument/hover" {
				return r.Hover, true
			}
			return r.Locations, true
		}
	}
	if lang == "rust" && rust.Available {
		if raw, ok := s.rustNavigation(method, uri, p); ok {
			return raw, true
		}
	}
	if (lang == "python" || lang == "haskell" || method == "textDocument/typeDefinition" || method == "textDocument/implementation") && s.accepts(path) && s.inScope(path) {
		if hits, ok := sourceLocations(s.ctx, s.syntax, load, method, uri, p.Position); ok {
			return hits, true
		}
	}
	switch method {
	case "textDocument/definition", "textDocument/references":
		if !s.accepts(path) {
			return []protocol.Location{}, true
		}
		if method == "textDocument/references" {
			refs := navigation.References(s.ctx, uri, p.Position, p.Context.IncludeDeclaration)
			if lang == "typescript" && s.inScope(path) {
				refs = s.addLocalDocReferences(navigation, uri, p.Position, refs)
			}
			return refs, true
		}
		return navigation.Definition(uri, p.Position), true
	case "textDocument/documentSymbol":
		if !s.accepts(path) {
			return []protocol.SymbolInfo{}, true
		}
		return s.documentSymbols(uri), true
	case "textDocument/hover":
		if sourceLanguage(path) == "dart" && s.accepts(path) {
			return s.syntax.DartHover(uri, p.Position), true
		}
		if sourceLanguage(path) == "python" && s.accepts(path) {
			if h := s.syntax.PythonHover(uri, p.Position); h != nil {
				return h, true
			}
		}
		if sourceLanguage(path) == "php" && s.accepts(path) {
			if hover := s.syntax.PHPHover(uri, p.Position); hover != nil {
				return hover, true
			}
		}
		return s.sourceHover(uri, p.Position), true
	case "textDocument/completion":
		data, _ := s.syntaxInput(uri)
		if data == nil {
			return nil, true
		}
		text := string(data)
		if sourceLanguage(path) == "c" && s.enabled("c") {
			if items, handled := s.syntax.CCompletion(s.ctx, uri, text, p.Position, s.typeView().read, &s.manifest.lastC); handled {
				return items, true
			}
		}
		if load != nil && (lang == "python" || lang == "zig" || lang == "lua" || lang == "dart") {
			return s.syntax.CompleteWithImports(uri, text, p.Position, load.load), true
		}
		if items := load.completeNamespace(path, text, p.Position); items != nil {
			return items, true
		}
		return s.syntax.Complete(uri, text, p.Position), true
	case "textDocument/implementation", "textDocument/prepareCallHierarchy", "textDocument/codeLens":
		return nil, true
	}
	return nil, false
}

// LSP registers single trigger characters for the whole server. Avoid
// loading dependencies for ordinary comparisons and type annotations in
// a mixed-language workspace. Explicitly invoked requests bypass this test.
func (s *session) validCompletionTrigger(uri string, at protocol.Position, trigger string) bool {
	if trigger != ">" && trigger != ":" {
		return true
	}
	path := filePath(uri)
	lang := sourceLanguage(path)
	cpp := lang == "cpp" || strings.HasSuffix(path, ".h") && s.enabled("cpp")
	suffix := "->"
	if trigger == ":" {
		if lang == "lua" {
			return true
		}
		if !cpp && lang != "php" && lang != "rust" && lang != "perl" && lang != "ruby" {
			return false
		}
		suffix = "::"
	} else if !cpp && lang != "c" && lang != "php" && lang != "perl" {
		return false
	}
	doc, open := s.open[uri]
	if !open {
		return true
	}
	end, valid := protocol.Offset(doc.Text, at)
	return valid && strings.HasSuffix(doc.Text[:end], suffix)
}
