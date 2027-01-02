package server

import (
	"slices"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/golang"
	"github.com/polymorphicat/one-lsp/internal/lexical"
	"github.com/polymorphicat/one-lsp/internal/rpc"
	"github.com/polymorphicat/one-lsp/internal/rust"
)

func (p params) workspaceRoots() []string {
	roots := make([]string, 0, len(p.WorkspaceFolders))
	if len(p.WorkspaceFolders) == 0 && p.RootURI != "" {
		roots = append(roots, p.RootURI)
	}
	for _, folder := range p.WorkspaceFolders {
		if uri := canonical(folder.URI); !slices.Contains(roots, uri) {
			roots = append(roots, uri)
		}
	}
	return roots
}

func (s *session) initialize(p params) (any, *rpcError) {
	if s.initialized {
		return nil, &rpcError{-32600, "already initialized"}
	}
	if !validIndexMode(p.Options.IndexMode) {
		return nil, &rpcError{-32602, "invalid indexMode"}
	}
	rustOptions := rust.Options{
		AllFeatures: p.Options.Cargo.AllFeatures, AllTargets: p.Options.Cargo.AllTargets,
		SetTest: p.Options.Cfg.SetTest, Cfgs: slices.Clone(p.Options.Cargo.Cfgs),
	}
	if err := rustOptions.Validate(); err != nil {
		return nil, &rpcError{-32602, err.Error()}
	}
	s.manifest = newManifest(p.Options.IndexMode)

	s.hierarchicalSymbols = p.Capabilities.TextDocument.DocumentSymbol.Hierarchical
	s.versionedEdits = p.Capabilities.Workspace.WorkspaceEdit.DocumentChanges
	s.refresh = p.Capabilities.Workspace.CodeLens.Refresh
	s.refreshDiagnostics = p.Capabilities.Workspace.Diagnostics.Refresh
	s.languages = p.Options.Languages
	s.rustOptions = rustOptions
	s.syntax = lexical.New()
	if err := s.syntax.SetFallbackFlags(p.Options.FallbackFlags); err != nil {
		return nil, &rpcError{-32602, err.Error()}
	}
	if s.manifest.lazy() {
		s.syntax.SetManifest(s.manifest.known)
	}
	s.sources.groups = p.Options.SourceGroups
	s.goIndex = golang.NewWithToolchain(p.Options.GoToolchain)
	if err := s.goIndex.SetBuild(p.Options.GoBuild); err != nil {
		return nil, &rpcError{-32602, err.Error()}
	}
	s.initialized = true
	s.graph = rpc.New(p.Options.Environment, s.index, s.goIndex)
	roots := p.workspaceRoots()
	if len(roots) > 0 && !p.Options.DisableCache {
		s.openCache()
	}
	// LanguageClient registers notification handlers after initialize.
	// Start the ordered scan on initialized for clients that opt in.
	if p.Options.Status && s.onProgress != nil {
		s.reporter = &progressReporter{send: s.onProgress, legacy: !p.indexStatusV1()}
		s.pendingRoots = roots
	} else {
		s.runRoots(roots, s.scan)
	}
	provider := workProvider(p.Capabilities.Window.WorkDoneProgress && s.manifest.lazy())
	declarations := provider
	if !s.providesDeclaration() {
		declarations = false
	}
	return map[string]any{
		"serverInfo": serverInfo(),
		"capabilities": map[string]any{
			"experimental":               p.indexCapabilities(s.manifest.mode, false),
			"diagnosticProvider":         diagnosticProvider(),
			"signatureHelpProvider":      map[string]any{"triggerCharacters": []string{"(", ","}},
			"declarationProvider":        declarations,
			"typeDefinitionProvider":     true,
			"inlayHintProvider":          rust.Available && s.enabled("rust"),
			"documentHighlightProvider":  true,
			"documentFormattingProvider": true,
			"foldingRangeProvider":       true,
			"selectionRangeProvider":     true,
			"semanticTokensProvider":     tokenProvider(),
			"codeActionProvider":         map[string]any{"codeActionKinds": []string{"source.organizeImports"}},
			"renameProvider":             map[string]bool{"prepareProvider": true},
			"implementationProvider":     provider,
			"callHierarchyProvider":      provider,
			"codeLensProvider":           map[string]bool{"resolveProvider": false},
			"positionEncoding":           "utf-16",
			"textDocumentSync":           map[string]any{"openClose": true, "change": 1, "save": true},
			"definitionProvider":         provider, "referencesProvider": provider, "hoverProvider": provider,
			"workspaceSymbolProvider": provider, "documentSymbolProvider": provider,
			"completionProvider": map[string]any{"triggerCharacters": s.completionTriggers()},
		},
	}, nil
}

func (s *session) changeDocument(method string, p params) {
	d := p.Document
	uri := d.URI
	switch method {
	case "textDocument/didOpen":
		// Virtual signatures and sources already belong to the bounded library cache.
		if !strings.HasPrefix(uri, "one-lsp:") {
			if strings.HasSuffix(uri, ".rs") {
				s.rust.Resume(filePath(uri), s.rustInput)
			}
			s.update(d)
			s.changedSource(uri)
		}
	case "textDocument/didChange":
		if prev, ok := s.open[uri]; ok && p.applyChange(&d, prev.Version) {
			s.update(d)
			s.changedSource(uri)
		}
	case "textDocument/didSave":
		s.saved(uri)
		s.cache.Flush()
	case "textDocument/didClose":
		path := filePath(uri)
		closed := s.open[uri]
		delete(s.seen, uri)
		delete(s.open, uri)
		data := s.reload(uri)
		s.manifest.closeTSBuffer(path, closed.Text, data)
		if s.restoreRustSource(path, data) {
			s.dirtyDiagnostics = true
		} else {
			s.invalidateDiskSource(path)
		}
		s.cache.Flush()
	}
}

func (s *session) watchedFiles(p params) {
	reload := false
	for _, change := range p.Files {
		if s.watchedFile(canonical(change.URI), change.Type == 3) {
			reload = true
		}
	}
	s.cache.Flush()
	if !reload {
		return
	}
	roots := s.roots
	if s.manifest.lazy() {
		roots = slices.DeleteFunc(slices.Clone(roots), func(root string) bool {
			_, loaded := s.reports[fileURI(root)]
			return !loaded
		})
	}
	s.runRoots(roots, s.reloadClasspath)
}

// Returns whether previously loaded classpaths need refreshing.
func (s *session) watchedFile(uri string, removed bool) bool {
	path := filePath(uri)
	if strings.HasSuffix(path, ".go") && !removed {
		s.watchGoPackage(path)
	}
	s.invalidateDiskSource(path)
	if root := s.compilationRoot(path); root != "" {
		s.refreshCompilation(root)
		return false
	}
	if s.graph.Changed(path) {
		return false
	}
	build := buildInput(path) && s.inScope(path)
	if build && !source(path) && !gradleCatalog(path) {
		return true
	}
	_, open := s.open[uri]
	switch {
	case open:
		s.saved(uri)
	case removed:
		s.manifest.forget(path)
		s.remove(uri)
	case s.manifest.lazy() && source(path) && s.accepts(path) && s.inScope(path) && s.manifest.files[path] == "":
		s.manifest.discover(path)
	default:
		s.reload(uri)
	}
	return build
}

func (s *session) invalidateDiskSource(path string) {
	if strings.HasSuffix(path, ".rs") || cargoConfig(path) {
		s.rust.Close()
		s.dirtyDiagnostics = true
	}
	if typedSource(path) || goConfig(path) {
		s.dirtyDiagnostics = true
	}
}

func (s *session) rescan() (any, *rpcError) {
	s.rust.Close()
	s.dirtyDiagnostics = true
	roots := make([]string, 0, len(s.roots))
	for _, root := range s.roots {
		roots = append(roots, fileURI(root))
	}
	s.runRoots(roots, s.scan)
	return s.stats(), nil
}

// Both sessions negotiate full document sync. Ignore stale versions.
func (p *params) applyChange(d *document, previous int) bool {
	if d.Version <= previous || len(p.Changes) == 0 {
		return false
	}
	d.Text = p.Changes[len(p.Changes)-1].Text
	return true
}

func (s *session) completionTriggers() []string {
	triggers := []string{"."}
	if s.enabled("c") || s.enabled("cpp") || s.enabled("php") || s.enabled("perl") {
		triggers = append(triggers, ">")
	}
	if s.enabled("cpp") || s.enabled("php") || s.enabled("rust") || s.enabled("perl") || s.enabled("ruby") {
		triggers = append(triggers, ":")
	}
	return triggers
}
