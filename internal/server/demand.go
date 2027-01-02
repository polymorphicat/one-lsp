package server

import (
	"bytes"
	"context"
	"path/filepath"
	"slices"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/golang"
	"github.com/polymorphicat/one-lsp/internal/jvm"
	"github.com/polymorphicat/one-lsp/internal/lexical"
	"github.com/polymorphicat/one-lsp/internal/protocol"
)

const onDemand = "onDemand"

// Loaded counts files whose contents were processed, including files
// rejected by the Go build constraints. Files in the index are counted
// separately. A failed read remains eligible for the next query.
type coverage struct {
	Seq        uint64 `json:"seq"`
	IndexMode  string `json:"indexMode"`
	Discovered int    `json:"discovered"`
	Loaded     int    `json:"loaded"`
	Failed     int    `json:"failed"`
	Coverage   string `json:"coverage"`
}

type manifest struct {
	seq            uint64
	mode           string
	files          map[string]protocol.ParseState
	dirs           map[string][]string
	jvmDirs        map[string][]string
	jvmNames       map[string][]string
	loaded, failed int
	prepared       map[string]bool
	goReady        map[string]bool
	lastSearch     *callerSearch
	symbolHints    map[string]*symbolHint
	tsWords        map[string]*tsWordHint
	tsReferences   *tsReferenceCache
	symbolScans    map[symbolScan]bool
	lastC          lexical.NativeCompletionCache
	lastTS         *tsCompletion
	tsEditor       *tsEditor
	tsProject      *tsReferenceProject
	tsDemand       tsDefinitionDemand
	tsConfigNames  map[string]bool
	lastCPP        lexical.NativeCompletionCache
}

func newManifest(mode string) *manifest {
	// Keep the initialization behavior of pre-0.16 clients.
	if mode == "" {
		mode = "preload"
	}
	return &manifest{mode: mode, files: map[string]protocol.ParseState{}, dirs: map[string][]string{}, jvmDirs: map[string][]string{}, jvmNames: map[string][]string{}}
}

func (m *manifest) lazy() bool { return m != nil && m.mode == onDemand }
func (m *manifest) status() coverage {
	if m == nil {
		return coverage{}
	}
	// Notifications and status reads run on the same ordered session worker.
	m.seq++
	c := coverage{Seq: m.seq, IndexMode: m.mode, Discovered: len(m.files), Loaded: m.loaded, Failed: m.failed, Coverage: "complete"}
	if c.Failed > 0 {
		c.Coverage = "incomplete"
	} else if c.Loaded < c.Discovered {
		c.Coverage = "partial"
	}
	return c
}

func (m *manifest) known(path string) bool { _, ok := m.files[path]; return ok }
func (m *manifest) discover(path string) {
	if m == nil || language(path) == "" {
		return
	}
	m.dropSymbolHint(path)
	if language(path) == "go" {
		m.resetGoGraph()
	}
	m.symbolScans = nil
	// A watcher can change a still-unparsed file without changing its state.
	m.lastSearch = nil
	if m.known(path) {
		return
	}
	m.prepared = nil
	m.lastTS = nil
	m.releaseTSProject()
	m.tsEditor = nil
	m.files[path] = ""
	if !m.lazy() {
		return
	}
	dir := filepath.Dir(path)
	if language(path) == "jvm" {
		if len(m.dirs[dir]) == 0 || !slices.Contains(m.jvmDirs[filepath.Base(dir)], dir) {
			m.jvmDirs[filepath.Base(dir)] = append(m.jvmDirs[filepath.Base(dir)], dir)
		}
		name := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
		m.jvmNames[name] = append(m.jvmNames[name], path)
	}
	m.dirs[dir] = append(m.dirs[dir], path)
}

func (m *manifest) mark(path string, state protocol.ParseState) {
	m.markSource(path, state, nil)
}

func (m *manifest) markSource(path string, state protocol.ParseState, data []byte) {
	if m == nil || language(path) == "" {
		return
	}
	// A caller scan may have already read this pending source. Indexing
	// those same bytes changes coverage, not the answers to reference queries.
	// Edits, watchers, missing evidence and failures still invalidate them.
	if m.files[path] == "" && state != "" && state != protocol.Failed && m.tsWords[path].matches(data) {
		m.dropPendingSymbolHint(path)
	} else {
		m.dropSymbolHint(path)
	}
	// A first load of an already discovered file cannot change a completed
	// import traversal. New files, edits, removals and failures can.
	if language(path) == "go" && (m.files[path] != "" || state == "" || state == protocol.Failed) {
		m.resetGoGraph()
	}
	if !m.known(path) {
		m.discover(path)
	} else if state == "" || state == protocol.Failed {
		m.lastSearch = nil
		m.symbolScans = nil
	} else if m.lastSearch != nil {
		// The pending set only shrank. Re-evaluate live bindings on the
		// next query, retaining hints for files still untouched on disk.
		m.lastSearch.ready = false
	}
	m.prepared = nil
	if prev := m.files[path]; prev == protocol.Failed {
		m.failed--
	} else if prev != "" {
		m.loaded--
	}
	m.files[path] = state
	if state == protocol.Failed {
		m.failed++
	} else if state != "" {
		m.loaded++
	}
}

func removeEntry(index map[string][]string, key, value string) {
	list := index[key]
	if i := slices.Index(list, value); i >= 0 {
		list = slices.Delete(list, i, i+1)
		if len(list) == 0 {
			delete(index, key)
		} else {
			index[key] = list
		}
	}
}

func (m *manifest) forget(path string) {
	if m == nil || !m.known(path) {
		return
	}
	m.mark(path, "")
	m.lastTS = nil
	m.releaseTSProject()
	m.tsEditor = nil
	delete(m.files, path)
	if !m.lazy() {
		return
	}
	dir := filepath.Dir(path)
	removeEntry(m.dirs, dir, path)
	if language(path) == "jvm" {
		name := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
		removeEntry(m.jvmNames, name, path)
	}
	if len(m.dirs[dir]) == 0 {
		removeEntry(m.jvmDirs, filepath.Base(dir), dir)
	}
}

// Each query runs on its session's ordered worker. All reads, including
// fallback scans, go through its own workspace or os.Root-backed reader.
type loadQuery struct {
	work workDone
	*manifest
	goIndex        *golang.Index
	jvm            *jvm.Index
	syntax         *lexical.Index
	ctx            context.Context
	peek           func(string) ([]byte, error)
	newPeek        func() func(string) ([]byte, error) // independent live readers only
	read           func(string)
	progress       func(string, int, int)
	betweenBatches func()
	started        bool
	symbolQuery    string
	scalaMiss      bool // only for this definition request, never the manifest
}

func (q *loadQuery) cancelled() bool { return q.ctx != nil && q.ctx.Err() != nil }

func (q *loadQuery) finish(flush func()) {
	q.work.finish()
	if !q.started {
		return
	}
	if flush != nil {
		flush()
	}
	q.progress("ready", 0, 0)
}

// Keep the retry behind the session's reader. A snapshot may only read
// candidates belonging to the negotiated revision.
func (q *loadQuery) jvmDefinition(idx *jvm.Index, uri string, at protocol.Position, read func(string) ([]byte, error)) []protocol.Location {
	defs := idx.Definition(uri, at)
	if q == nil || len(defs) != 0 || q.scalaMiss || !q.known(filePath(uri)) || !idx.NeedsSources(uri, at) {
		return defs
	}
	q.retryJVM(uri, at, read)
	if q.cancelled() {
		return nil
	}
	return idx.Definition(uri, at)
}

func (q *loadQuery) pending(path string) bool {
	state, exists := q.files[path]
	return exists && (state == "" || state == protocol.Failed)
}

func (q *loadQuery) load(path string) {
	if q.cancelled() || !q.pending(path) {
		return
	}
	q.started = true
	q.work.report("loading", q.loaded, len(q.files))
	q.progress("loading", q.loaded, len(q.files))
	q.read(path)
}

func (q *loadQuery) all(langs ...string) {
	q.expand(func(path string) bool { return len(langs) == 0 || slices.Contains(langs, language(path)) })
}

func (q *loadQuery) expand(accept func(string) bool) {
	if q.loaded == len(q.files) {
		return
	}
	var files []string
	for path := range q.files {
		if q.pending(path) && accept(path) {
			files = append(files, path)
		}
	}
	q.loadFiles(files)
}

func (q *loadQuery) loadFiles(files []string) {
	slices.Sort(files)
	files = slices.Compact(files)
	for i, path := range files {
		if q.cancelled() {
			break
		}
		q.started = true
		q.work.report("expanding", i, len(files))
		q.progress("expanding", i, len(files))
		q.read(path)
	}
}

func (q *loadQuery) dependencies(path string, at protocol.Position) {
	if !q.known(path) || q.prepared[path] || q.loaded == len(q.files) {
		return
	}
	switch language(path) {
	case "go":
		q.goImports(path)
	case "lexical":
		q.load(path)
		switch lexical.Family(path) {
		case "lua":
			if q.syntax.ScopeAt(path, at) != lexical.Namespace {
				q.syntax.FollowImport(path, at, q.load)
				return
			}
		case "julia":
			if q.syntax.ScopeAt(path, at) == lexical.Imports {
				if q.syntax.JuliaUsesSibling(path, q.syntax.LookupName(path, at)) {
					q.juliaCandidates(path, "")
				}
				q.syntax.FollowImport(path, at, q.load)
			}
			return
		case "rust", "ecma", "python", "zig", "dart":
			q.syntax.FollowImport(path, at, q.load)
			return
		}
		switch q.syntax.ScopeAt(path, at) {
		case lexical.Local:
			if q.syntax.CPPNeedsImports(path, at) {
				q.imports(path)
			}
			return
		case lexical.Namespace:
			if lexical.Language(path) == "powershell" {
				if accept := q.syntax.PowerShellModuleFiles(path, q.load); accept != nil {
					q.expand(accept)
				}
				return
			}
			if lexical.Language(path) == "php" && q.phpDefinition(path, at) {
				return
			}
			if q.peek != nil && len(q.files) >= 32 && q.namedReferences(path, at) {
				if lexical.Family(path) == "lua" {
					if module := q.syntax.LuaPatchInput(path, at); module != "" {
						q.loadFiles(q.scanCandidates(q.syntax.RelatedFiles(path), func(_ string, src []byte) bool {
							return bytes.Contains(src, []byte(module)) && bytes.Contains(src, []byte("require"))
						}))
					}
				}
				return
			}
			q.expand(q.syntax.RelatedFiles(path))
		case lexical.Imports:
			if lexical.Family(path) == "native" && q.nativeDefinition(path, at) {
				// A parameter type or a macro selecting the active branch
				// can come from a header that never spells the callee's name.
				if q.syntax.CPPNeedsCallers(path, at) || q.syntax.CPPNeedsImports(path, at) {
					q.imports(path)
				}
				return
			}
			q.imports(path)
			// A later query may still need a namespace or module search.
			if lexical.NeedsNamespace(path) || lexical.Language(path) == "powershell" {
				return
			}
		}
	case "jvm":
		q.jvmSources(path)
	}
	if !q.cancelled() && q.failed == 0 {
		if q.prepared == nil {
			q.prepared = make(map[string]bool)
		}
		q.prepared[path] = true
	}
}

func (q *loadQuery) goImports(path string) {
	q.goImportDir(filepath.Dir(path), strings.HasSuffix(path, "_test.go"))
}

func (q *loadQuery) goImportDir(root string, includeTests bool) {
	q.goImportSet(map[string]bool{root: includeTests})
}

// Both session types load the same diagnostic inputs. Only the workspace
// may additionally discover an external JVM classpath.
func (q *loadQuery) diagnosticInputs(path string, at protocol.Position) {
	switch sourceLanguage(path) {
	case "zig":
		q.load(path)
		q.syntax.ZigInputs(path, q.load)
	case "csharp", "php":
		q.load(path)
		if lexical.Language(path) == "php" {
			q.withPHPTypes(path, func(load func(string)) { q.syntax.PHPMethodInputs(path, "", load) })
		}
		names, includes := q.syntax.LiteralCallInputs(path)
		if includes {
			q.imports(path)
		}
		q.namespaceSuppliers(path, names)
	case "dart":
		q.load(path)
		q.syntax.DartInputs(path, q.load)
	case "python":
		q.load(path)
		q.syntax.PythonInputs(path, q.load)
	case "c", "cpp":
		q.imports(path)
	case "java", "kotlin", "scala", "groovy", "go":
		if protocol.GradleScript(path) {
			q.load(path)
			return
		}
		q.dependencies(path, at)
	default:
		q.load(path)
	}
}

func (q *loadQuery) walk(first string, visit func(string) []string) {
	seen := map[string]bool{first: true}
	queue := []string{first}
	for len(queue) > 0 && !q.cancelled() {
		next := queue[0]
		queue = queue[1:]
		for _, dep := range visit(next) {
			if !seen[dep] {
				seen[dep] = true
				queue = append(queue, dep)
			}
		}
	}
}

func (q *loadQuery) jvmSources(path string) {
	dirs := map[string]bool{}
	packages := map[string]bool{}
	q.walk(path, func(f string) []string {
		q.load(f)
		var next []string
		addDir := func(dir string) {
			if dirs[dir] {
				return
			}
			dirs[dir] = true
			for _, other := range q.dirs[dir] {
				if language(other) == "jvm" && jvm.BuildLanguage(other) == "" && !strings.HasSuffix(other, ".sbt") && (!protocol.GradleScript(other) || protocol.GradleScript(path)) {
					next = append(next, other)
				}
			}
		}
		addDir(filepath.Dir(f))
		pkgs, names := q.jvm.SourceHints(fileURI(f))
		for _, pkg := range pkgs {
			if packages[pkg] {
				continue
			}
			packages[pkg] = true
			suffix := strings.ReplaceAll(pkg, ".", string(filepath.Separator))
			for _, dir := range q.jvmDirs[filepath.Base(suffix)] {
				if strings.HasSuffix(dir, string(filepath.Separator)+suffix) {
					addDir(dir)
				}
			}
		}
		for _, name := range names {
			next = append(next, q.jvmNames[name]...)
		}
		return next
	})
}

func validIndexMode(mode string) bool { return mode == "" || mode == onDemand || mode == "preload" }
func (p params) indexStatusV1() bool {
	return p.Options.Status && p.Options.IndexStatusVersion == 1
}

func (p params) indexCapabilities(mode string, snapshot bool) map[string]any {
	caps := map[string]any{"indexMode": mode, "oneLspIndexStatus": p.indexStatusV1()}
	if p.indexStatusV1() {
		caps["indexStatusVersion"] = 1
	}
	if !snapshot {
		caps["oneLspGoImpact"] = true
		caps["oneLspGoBuild"] = true
	}
	if snapshot {
		if p.Options.ReferenceCoverage == 1 && p.Options.GitBlobs != nil {
			caps["referenceCoverageVersion"] = 1
		}
		caps["oneLspSnapshotFiles"] = true
		caps["oneLspGitBlobs"] = true
	}
	return caps
}

func (w *workspace) ensureClasspath(q *loadQuery, path string) {
	if !w.jvmEnabled() {
		return
	}
	for _, root := range w.roots {
		if _, ok := w.reports[fileURI(root)]; ok || q.cancelled() {
			continue
		}
		if path != "" {
			if rel, err := filepath.Rel(root, path); err != nil || !filepath.IsLocal(rel) {
				continue
			}
		}
		q.started = true
		w.reloadClasspath(root)
	}
}

// Resolve build links only against known scripts in this session. An
// unresolved module or property must not trigger a full JVM source walk.
func (q *loadQuery) buildFiles(path string, at protocol.Position) bool {
	switch {
	case filepath.Base(path) == "pom.xml":
		q.expand(func(p string) bool { return filepath.Base(p) == "pom.xml" })
	case strings.HasSuffix(path, ".gradle"), protocol.GradleScript(path), gradleCatalog(path):
		q.expand(func(p string) bool { return strings.HasSuffix(p, ".gradle") || protocol.GradleScript(p) })
		if !gradleCatalog(path) && q.jvm.NeedsSources(fileURI(path), at) {
			return false
		}
	case strings.HasSuffix(path, ".sbt"):
		q.load(path)
		dir := filepath.Join(filepath.Dir(path), "project")
		for _, p := range q.dirs[dir] {
			if filepath.Ext(p) == ".scala" {
				q.load(p)
			}
		}
	default:
		return false
	}
	return true
}

// Workspace-only policy decides when RPC or a classpath is needed. The
// loadQuery itself can be used without either capability by snapshots.
func (w *workspace) prepare(q *loadQuery, method, uri, itemURI string, at protocol.Position) {
	if method == "callHierarchy/incomingCalls" || method == "callHierarchy/outgoingCalls" {
		uri = canonical(itemURI)
	}
	path := filePath(uri)
	switch method {
	case "textDocument/declaration":
		if !w.accepts(path) || !w.inScope(path) {
			return
		}
		switch sourceLanguage(path) {
		case "c":
			q.cDeclaration(path, at)
		case "cpp":
			q.imports(path)
		default:
			w.prepareDocument(q, "textDocument/definition", uri, at)
		}
	case "textDocument/prepareRename":
		if !w.renameSource(path) {
			return
		}
		if sourceLanguage(path) == "csharp" {
			// An interface method can only be prepared after its implicit
			// implementations have been linked, even on the first request.
			w.prepareCallers(q, "textDocument/references", path, at)
			return
		}
		w.prepareDocument(q, "textDocument/definition", uri, at)
	case "textDocument/rename":
		if !w.renameSource(path) {
			return
		}
		// Reverse navigation may stop after a candidate search. A rename
		// also needs declarations that can capture the proposed name.
		switch language(path) {
		case "lexical":
			q.lexicalReferences(path)
		case "jvm":
			w.ensureClasspath(q, "")
			q.all("jvm")
		case "go":
			q.all("go")
		}
	case "oneLsp/impact":
		if language(path) == "go" && w.enabled("go") {
			q.all("go")
		}
	case "textDocument/diagnostic":
		if !w.accepts(path) {
			return
		}
		lang := sourceLanguage(path)
		if lang == "java" || lang == "groovy" || lang == "kotlin" && !protocol.GradleScript(path) {
			w.ensureClasspath(q, path)
		}
		q.diagnosticInputs(path, at)
	case "textDocument/signatureHelp", "textDocument/codeAction":
		if !w.accepts(path) {
			return
		}
		if language(path) == "go" {
			q.dependencies(path, at)
		} else {
			q.load(path)
		}
	case "textDocument/semanticTokens/full":
		if w.accepts(path) {
			q.load(path)
		}
	case "workspace/symbol":
		q.workspaceSymbols(q.symbolQuery)
	case "oneLsp/rpc", "oneLsp/previewRPCBindings", "oneLsp/rpcTarget":
		w.prepareRPC(q)
	case "textDocument/references", "textDocument/implementation", "callHierarchy/incomingCalls":
		w.prepareCallers(q, method, path, at)
	case "callHierarchy/outgoingCalls", "textDocument/definition", "textDocument/documentHighlight", "textDocument/typeDefinition", "textDocument/hover", "textDocument/completion",
		"textDocument/prepareCallHierarchy", "textDocument/documentSymbol", "textDocument/codeLens":
		w.prepareDocument(q, method, uri, at)
	}
}

func (w *workspace) prepareRPC(q *loadQuery) {
	q.all("go", "jvm")
	w.ensureClasspath(q, "")
}

// Discover indirect subclasses even if they inherit through an alias. Only
// possible class definitions need parsing. Base imports are followed lazily.
func (q *loadQuery) pythonImplementations(path, name string) {
	if q.loaded == len(q.files) {
		return
	}
	if q.peek == nil || len(q.files) < 32 {
		q.lexicalReferences(path)
		return
	}
	if name == "" {
		name = "class"
	}
	key := symbolScan{scope: "\x00python-implementation:" + path, word: name}
	q.callerCandidates(key, q.syntax.RelatedFiles(path), func(data, word []byte) bool {
		return containsIdentifier(data, []byte("class")) && containsIdentifier(data, word)
	})
}

func (q *loadQuery) lexicalCallers(method, path string, at protocol.Position) {
	if method == "textDocument/implementation" {
		switch lexical.Family(path) {
		case "native":
			// Search for implementations only after the declaration is known.
			q.imports(path)
			return
		case "lua", "php":
			q.lexicalReferences(path)
			return
		case "python", "zig":
			q.load(path)
			return
		case "shellscript", "ruby", "r", "swift", "powershell", "perl", "elixir", "haskell", "julia", "clojure":
			q.dependencies(path, at)
			return
		}
	}
	needCallers := method == "textDocument/references" || method == "textDocument/implementation" && sourceLanguage(path) == "csharp"
	if needCallers && !q.selectCallers(path, at) {
		q.lexicalReferences(path)
	}
}

func (w *workspace) prepareCallers(q *loadQuery, method, path string, at protocol.Position) {
	if q.buildFiles(path, at) {
		w.ensureClasspath(q, path)
		return
	}
	lang := language(path)
	if lang == "lexical" {
		if w.accepts(path) {
			q.lexicalCallers(method, path, at)
		}
		return
	}
	if lang == "" {
		// Includes virtual library sources and Gradle version catalogs.
		lang = "jvm"
	}
	// Only a configured service can have callers in another language.
	if w.graph.CrossLanguage() {
		w.prepareRPC(q)
		return
	}
	if lang == "go" && method == "textDocument/references" && w.accepts(path) && (q.goFunction(path, at, true) || q.goReferences(path, at)) {
		return
	}
	if lang != "go" {
		w.ensureClasspath(q, "")
	}
	if lang == "jvm" && method == "textDocument/references" && w.accepts(path) && q.selectCallers(path, at) {
		return
	}
	q.all(lang)
}

func (q *loadQuery) lexicalType(path string) {
	switch lexical.Family(path) {
	case "native":
		q.imports(path)
	case "python", "lua", "php", "zig", "swift":
		q.load(path)
	}
}

func (w *workspace) prepareDocument(q *loadQuery, method, uri string, at protocol.Position) {
	path := filePath(uri)
	if language(path) == "lexical" {
		if !w.accepts(path) {
			return
		}
		switch method {
		case "textDocument/definition", "textDocument/documentHighlight", "textDocument/hover":
			q.dependencies(path, at)
		case "textDocument/typeDefinition":
			q.lexicalType(path)
		case "textDocument/completion":
			q.load(path)
			switch lexical.Family(path) {
			case "native", "shellscript", "ruby", "powershell", "r":
				q.imports(path)
			case "ecma", "rust", "dart", "lua", "zig", "perl":
				for _, dep := range q.syntax.Dependencies(path, q.known) {
					q.load(dep)
				}
			}
		case "textDocument/documentSymbol":
			q.load(path)
		}
		return
	}
	q.load(path)
	if method == "textDocument/documentSymbol" || !q.known(path) {
		return
	}
	if w.graph.NeedsPeers(uri) && w.graph.CrossLanguage() {
		w.prepareRPC(q)
	}
	if method == "textDocument/codeLens" {
		return
	}
	if language(path) == "go" && method == "textDocument/definition" && q.goFunction(path, at, false) {
		return
	}
	if language(path) == "jvm" {
		w.ensureClasspath(q, path)
		if q.buildFiles(path, at) {
			if method == "textDocument/typeDefinition" && q.jvm.LocalTypeNeedsSources(uri, at) {
				q.dependencies(path, at)
			}
			return
		}
		if method == "textDocument/definition" {
			if q.directJVM(path, at) {
				return
			}
			if q.absentScalaName(uri, at) {
				q.scalaMiss = true
				return
			}
		}
	}
	q.dependencies(path, at)
}

// An explicit class import can usually be answered after reading two files.
// This is position-specific, so it must not mark the entire file prepared.
func (q *loadQuery) directJVM(path string, at protocol.Position) bool {
	q.load(path)
	uri := fileURI(path)
	if !q.jvm.NeedsSources(uri, at) {
		return true
	}
	qualified, name := q.jvm.DirectImport(uri, at)
	if name == "" {
		return q.directKotlin(uri, at)
	}
	for _, candidate := range q.jvmNames[name] {
		q.load(candidate)
	}
	return q.jvm.DirectSourceHit(uri, at, qualified)
}

// Avoid constructing unrelated syntax trees for a Kotlin overload miss.
// The snapshot reader still checks every candidate against the caller's blobs.
func (q *loadQuery) retryJVM(uri string, at protocol.Position, read func(string) ([]byte, error)) {
	name := q.jvm.MissingCall(uri, at)
	if name == "" {
		q.all("jvm")
		return
	}
	q.expand(func(path string) bool {
		if q.cancelled() || language(path) != "jvm" || jvm.BuildLanguage(path) != "" {
			return false
		}
		data, err := read(path)
		return err != nil || bytes.Contains(data, []byte(name))
	})
}

func (q *loadQuery) imports(path string) {
	q.walk(path, func(p string) []string {
		q.load(p)
		q.syntax.NativeConfigs(p, q.load)
		return q.syntax.Dependencies(p, q.known)
	})
}

func (q *loadQuery) lexicalReferences(path string) {
	related := q.syntax.RelatedFiles(path)
	q.expand(related)
	if lexical.Family(path) == "native" {
		for candidate := range q.files {
			if q.cancelled() {
				return
			}
			if related(candidate) {
				q.syntax.NativeConfigs(candidate, q.load)
			}
		}
	}
}
