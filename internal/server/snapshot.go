package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"log"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/polymorphicat/one-lsp/internal/golang"
	"github.com/polymorphicat/one-lsp/internal/jvm"
	"github.com/polymorphicat/one-lsp/internal/lexical"
	"github.com/polymorphicat/one-lsp/internal/protocol"
	"github.com/polymorphicat/one-lsp/internal/rust"
)

// One snapshot session owns exactly one immutable revision. Keep the source
// reader independent of the editor workspace: no build, VCS, RPC, artifact
// cache or SDK discovery is appropriate for an untrusted review snapshot.
type snapshot struct {
	manifestID, revision string
	unavailable          map[string]bool
	blobs                blobManifest
	onWork               func(any)
	manifest             *manifest
	reporter             *progressReporter
	onProgress           func(indexProgress)
	startupMS            int64
	root                 string
	source               fs.FS
	handle               *os.Root
	syntax               *lexical.Index
	rust                 rust.Engine
	goIndex              *golang.Index
	jvm                  *jvm.Index
	open                 map[string]int
	typeOverlays         map[string]string
	disk                 map[string]bool
	ready, shutdown      bool
}

func (s *snapshot) release() {
	s.rust.Close()
	if s.handle != nil {
		s.handle.Close()
	}
}

const snapshotLimit = 8 << 20

func snapshotPath(uri string) string {
	u, err := url.Parse(uri)
	if err != nil || u.User != nil || u.RawQuery != "" || u.Fragment != "" || strings.IndexByte(u.Path, 0) >= 0 {
		return ""
	}
	for _, s := range strings.Split(u.Path, "/") {
		if s == ".." {
			return ""
		}
	}
	return filePath(uri)
}

func (s *snapshot) document(uri string) (string, *rpcError) {
	path := snapshotPath(uri)
	rel, err := filepath.Rel(s.root, path)
	if path == "" || err != nil || !filepath.IsLocal(rel) || rel == "." {
		return "", &rpcError{-32602, "outsideSnapshot"}
	}
	parts := strings.Split(filepath.ToSlash(rel), "/")
	for i, part := range parts {
		if ignored(part) && !(directGoPackage(parts, i) && s.goIndex.HasModule(filepath.Dir(path))) {
			return "", &rpcError{-32602, "excludedPath"}
		}
	}
	if language(rel) == "" && !tsConfig(rel) && !dartConfig(rel) && rel != compileCommands {
		return "", &rpcError{-32004, "unsupportedLanguage"}
	}
	return filepath.ToSlash(rel), nil
}

func (s *snapshot) uri(rel string) string {
	return fileURI(filepath.Join(s.root, filepath.FromSlash(rel)))
}

func (s *snapshot) update(rel string, data []byte) error {
	uri := s.uri(rel)
	var state protocol.ParseState
	var err error
	switch language(rel) {
	case "lexical":
		state, err = updateSource(s.syntax, uri, data)
	case "go":
		state = s.goIndex.Update(uri, data, true)
	case "jvm":
		state, err = updateSource(s.jvm, uri, data)
	default:
		if rel == compileCommands {
			s.refreshCompilation(data)
		} else if tsConfig(rel) {
			s.manifest.setTSConfig(filePath(uri), true)
		} else if dartConfig(rel) {
			s.syntax.DartConfig(filePath(uri), data)
		} else if filepath.Base(rel) == "Cargo.toml" {
			s.syntax.Cargo(filePath(uri), data)
		} else {
			s.manifest.resetGoGraph()
			s.goIndex.Config(filePath(uri), data)
		}
		return nil
	}
	s.manifest.markSource(filePath(uri), state, data)
	return err
}

func (s *snapshot) remove(rel string) {
	uri := s.uri(rel)
	switch language(rel) {
	case "lexical":
		s.syntax.Remove(uri)
	case "":
		if rel == compileCommands {
			s.refreshCompilation(nil)
		} else if dartConfig(rel) {
			s.syntax.DartConfig(filePath(uri), nil)
		}
	case "go":
		s.goIndex.Remove(uri)
	case "jvm":
		s.jvm.Remove(uri)
	}
}

func (s *snapshot) read(rel string) error {
	data, err := s.readBytes(rel)
	if err != nil {
		return err
	}
	return s.update(rel, data)
}

func (s *snapshot) peek(path string) ([]byte, error) {
	rel, err := filepath.Rel(s.root, path)
	if err != nil {
		return nil, err
	}
	return s.readBytes(filepath.ToSlash(rel))
}

func (s *snapshot) readBytes(rel string) ([]byte, error) {
	f, err := s.source.Open(rel)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() || st.Size() > snapshotLimit {
		return nil, fmt.Errorf("snapshot file not regular or too large: %s", rel)
	}
	data, err := io.ReadAll(io.LimitReader(f, snapshotLimit+1))
	if err != nil {
		return nil, err
	}
	if len(data) > snapshotLimit {
		return nil, fmt.Errorf("snapshot file too large: %s", rel)
	}
	if !s.blobs.matches(rel, data) {
		return nil, fmt.Errorf("snapshot version mismatch: %s", rel)
	}
	return data, nil
}

func (s *snapshot) scan(ctx context.Context) error {
	var packageDirs []string
	visit := func(name string, e fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			return err
		}
		if e.IsDir() && ignored(e.Name()) {
			if goPackageDir(e.Name()) {
				packageDirs = append(packageDirs, name)
			}
			return fs.SkipDir
		}
		if !e.Type().IsRegular() || (language(name) == "" && e.Name() != "go.mod" && e.Name() != "go.work" && e.Name() != "Cargo.toml" && !tsConfig(name) && !dartConfig(name) && name != compileCommands) {
			return nil
		}
		if s.blobs != nil {
			if _, ok := s.blobs[name]; !ok {
				return nil
			}
		}
		if info, err := e.Info(); err != nil {
			return err
		} else if info.Size() > snapshotLimit {
			log.Printf("skipped oversized snapshot file %q", name)
			return nil
		}
		s.disk[name] = true
		if tsConfig(name) {
			s.manifest.setTSConfig(filepath.Join(s.root, filepath.FromSlash(name)), true)
			return nil
		}
		if language(name) != "" {
			s.manifest.discover(filepath.Join(s.root, filepath.FromSlash(name)))
			if s.manifest.lazy() || s.reporter != nil {
				return nil
			}
		}
		return s.read(name)
	}
	if err := fs.WalkDir(s.source, ".", visit); err != nil {
		return err
	}
	for _, dir := range packageDirs {
		if !s.goIndex.HasModule(filepath.Join(s.root, filepath.FromSlash(dir))) {
			continue
		}
		entries, err := fs.ReadDir(s.source, dir)
		if err != nil {
			return err
		}
		for _, e := range entries {
			if e.Type().IsRegular() && strings.HasSuffix(e.Name(), ".go") {
				if err := visit(dir+"/"+e.Name(), e, nil); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func (s *snapshot) initialize(ctx context.Context, p params) (any, *rpcError) {
	if !validIndexMode(p.Options.IndexMode) {
		return nil, &rpcError{-32602, "invalid indexMode"}
	}
	// A legacy server must reject a pinned checkout instead of silently
	// treating it as an unrestricted root. Never send it as rootUri.
	if p.Options.SnapshotRoot != "" {
		if p.RootURI != "" || len(p.WorkspaceFolders) != 0 || p.Options.GitBlobs == nil {
			return nil, &rpcError{-32602, "invalid pinned snapshot"}
		}
		p.RootURI = p.Options.SnapshotRoot
	}
	if !p.Options.GitBlobs.valid() {
		return nil, &rpcError{-32602, "invalid snapshot file manifest"}
	}
	start := time.Now()
	root := snapshotPath(p.RootURI)
	if p.RootURI == "" && len(p.WorkspaceFolders) == 1 {
		root = snapshotPath(p.WorkspaceFolders[0].URI)
	}
	if root == "" || len(p.WorkspaceFolders) > 1 || (len(p.WorkspaceFolders) == 1 && root != snapshotPath(p.WorkspaceFolders[0].URI)) {
		return nil, &rpcError{-32602, "one local file rootUri per snapshot session is required"}
	}
	st, err := os.Lstat(root)
	if err != nil || !st.IsDir() {
		return nil, &rpcError{-32602, "invalid snapshot directory"}
	}
	dir, err := os.OpenRoot(root)
	if err != nil {
		return nil, &rpcError{-32602, "cannot open snapshot root"}
	}
	next := snapshot{
		blobs: p.Options.GitBlobs, onWork: s.onWork, manifest: newManifest(p.Options.IndexMode),
		root: root, handle: dir, source: dir.FS(), syntax: lexical.New(root),
		goIndex: golang.NewSnapshot(), jvm: jvm.New(), open: map[string]int{}, disk: map[string]bool{},
	}
	if err := next.syntax.SetFallbackFlags(p.Options.FallbackFlags); err != nil {
		dir.Close()
		return nil, &rpcError{-32602, err.Error()}
	}
	if next.manifest.lazy() {
		next.syntax.SetManifest(next.manifest.known)
	}
	if p.indexStatusV1() && s.onProgress != nil {
		next.reporter = &progressReporter{send: s.onProgress, root: 1, roots: 1}
	}
	if p.Options.ReferenceCoverage == 1 && next.blobs != nil {
		next.manifestID = next.blobs.identity()
		next.revision = p.Options.Revision
	}
	if err := next.scan(ctx); err != nil || ctx.Err() != nil || next.blobs != nil && len(next.disk) != len(next.blobs) {
		dir.Close()
		if next.blobs != nil {
			return nil, versionUnavailable()
		}
		log.Printf("snapshot index: %v", err)
		return nil, &rpcError{-32002, "indexNotReady"}
	}
	next.startupMS = max(1, time.Since(start).Milliseconds())
	*s = next
	provider := workProvider(p.Capabilities.Window.WorkDoneProgress && s.manifest.lazy())
	return map[string]any{
		"serverInfo": serverInfo(),
		"capabilities": map[string]any{
			"experimental":     p.indexCapabilities(s.manifest.mode, true),
			"positionEncoding": "utf-16", "definitionProvider": provider, "referencesProvider": provider,
			"diagnosticProvider":  diagnosticProvider(),
			"declarationProvider": provider, "implementationProvider": provider, "typeDefinitionProvider": provider,
			"textDocumentSync": map[string]any{"openClose": true, "change": 1},
		},
	}, nil
}

func (s *snapshot) dispatch(ctx context.Context, req request) (any, *rpcError) {
	if s.shutdown {
		return nil, &rpcError{-32600, "server has shut down"}
	}
	var p params
	if len(req.Params) > 0 && json.Unmarshal(req.Params, &p) != nil {
		return nil, &rpcError{-32602, "invalid params"}
	}
	if req.Method == "initialize" {
		if s.handle != nil {
			return nil, &rpcError{-32600, "already initialized"}
		}
		return s.initialize(ctx, p)
	}
	if s.handle == nil {
		return nil, &rpcError{-32002, "indexNotReady"}
	}
	switch req.Method {
	case "initialized":
		return s.initialized(ctx)
	case "oneLsp/status":
		if s.reporter == nil {
			return nil, &rpcError{-32601, "snapshot status not enabled"}
		}
		return s.stats(), nil
	case "shutdown":
		s.release()
		*s = snapshot{shutdown: true}
		return nil, nil
	case "$/setTrace", "workspace/didChangeWatchedFiles":
		return nil, nil
	case "oneLsp/referencesWithCoverage":
		if s.manifestID == "" {
			return nil, &rpcError{-32601, "coverage requires a negotiated pinned manifest"}
		}
	case "textDocument/didOpen", "textDocument/didChange", "textDocument/didClose", "textDocument/diagnostic",
		"textDocument/declaration", "textDocument/definition", "textDocument/references",
		"textDocument/typeDefinition", "textDocument/implementation":
	default:
		return nil, &rpcError{-32601, "method not found in snapshot mode"}
	}
	if !s.ready {
		return nil, &rpcError{-32002, "indexNotReady"}
	}

	rel, failure := s.document(p.Document.URI)
	if failure != nil {
		return nil, failure
	}
	switch req.Method {
	case "textDocument/didOpen", "textDocument/didChange", "textDocument/didClose":
		if s.blobs != nil {
			return nil, &rpcError{-32602, "outside immutable revision"}
		}
		return s.changeDocument(req.Method, rel, p)
	}
	if tsConfig(rel) || dartConfig(rel) || rel == compileCommands {
		return nil, &rpcError{-32004, "unsupportedLanguage"}
	}
	if s.blobs != nil && !s.disk[rel] {
		return nil, &rpcError{-32602, "outside immutable revision"}
	}
	return s.query(ctx, req, rel, p)
}

func (s *snapshot) initialized(ctx context.Context) (any, *rpcError) {
	// Send custom notifications only after the initialize handshake.
	// The ordered worker finishes an opted-in preload before any query.
	if !s.ready && s.reporter != nil && !s.manifest.lazy() {
		start := time.Now()
		paths := slices.Sorted(maps.Keys(s.manifest.files))
		for i, path := range paths {
			if ctx.Err() != nil {
				return nil, requestCancelled()
			}
			s.progress("sources", i, len(paths))
			s.load(path)
		}
		s.startupMS += time.Since(start).Milliseconds()
	}
	s.ready = true
	s.progress("ready", 0, 0)
	return nil, nil
}

// Only legacy snapshots allow a document overlay. Pinned sessions reject
// edits before this method, even for a path in the manifest.
func (s *snapshot) changeDocument(method, rel string, p params) (any, *rpcError) {
	d := p.Document
	d.URI = s.uri(rel)
	switch method {
	case "textDocument/didOpen", "textDocument/didChange":
		if method == "textDocument/didChange" {
			v, ok := s.open[rel]
			if !ok || !p.applyChange(&d, v) {
				return nil, nil
			}
		}
		if len(d.Text) > snapshotLimit {
			return nil, &rpcError{-32602, "snapshot document too large"}
		}
		if err := s.update(rel, []byte(d.Text)); err != nil {
			return nil, &rpcError{-32602, "cannot index snapshot document"}
		}
		s.open[rel] = d.Version
		rustSource := strings.HasSuffix(rel, ".rs")
		if rustSource {
			s.rust.Change(filePath(d.URI), d.Text)
		}
		if rustSource || typedSource(rel) && language(rel) != "go" {
			if s.typeOverlays == nil {
				s.typeOverlays = map[string]string{}
			}
			s.typeOverlays[rel] = d.Text
		}
		return nil, nil
	case "textDocument/didClose":
		if _, ok := s.open[rel]; ok {
			delete(s.open, rel)
			delete(s.typeOverlays, rel)
			if strings.HasSuffix(rel, ".rs") {
				s.rust.Close()
			}
			if tsConfig(rel) {
				s.manifest.setTSConfig(filePath(d.URI), s.disk[rel])
				return nil, nil
			}
			s.remove(rel)
			s.manifest.forget(filePath(d.URI))
			if s.disk[rel] {
				if err := s.read(rel); err != nil {
					s.manifest.mark(filePath(d.URI), protocol.Failed)
					log.Printf("snapshot close: %v", err)
				}
			}
		}
	}
	return nil, nil
}

func versionUnavailable() *rpcError { return &rpcError{-32003, "snapshotVersionUnavailable"} }

func (s *snapshot) query(ctx context.Context, req request, rel string, p params) (any, *rpcError) {
	// A provider may discover an input after query preparation. Retry
	// outstanding reads here so restoring a blob unblocks the same request.
	for name := range s.unavailable {
		if ctx.Err() != nil {
			return nil, requestCancelled()
		}
		s.load(filepath.Join(s.root, filepath.FromSlash(name)))
		if s.unavailable[name] {
			return nil, versionUnavailable()
		}
	}
	uri := s.uri(rel)
	path := filePath(uri)
	var load *loadQuery
	if s.manifest.lazy() {
		load = &loadQuery{
			work: workDone{token: p.WorkDoneToken, send: s.onWork}, manifest: s.manifest, ctx: ctx,
			goIndex: s.goIndex, jvm: s.jvm, syntax: s.syntax, read: s.load, peek: s.peek, progress: s.progress,
		}
		defer load.finish(nil)
		load.prepareSnapshot(req.Method, path, p.Position)
		if ctx.Err() != nil {
			return nil, requestCancelled()
		}
	}
	if len(s.unavailable) > 0 {
		return nil, versionUnavailable()
	}
	switch req.Method {
	case "oneLsp/referencesWithCoverage":
		return s.referencesWithCoverage(ctx, req, uri, p)
	case "textDocument/diagnostic":
		return s.diagnostic(ctx, rel, p.PreviousResultID)
	}
	sites, failure := s.locations(ctx, load, req.Method, uri, p)
	// Some providers continue the lazy scan during name resolution.
	if len(s.unavailable) > 0 {
		return nil, versionUnavailable()
	}
	if ctx.Err() != nil {
		return nil, requestCancelled()
	}
	return sites, failure
}

func (s *snapshot) locations(ctx context.Context, load *loadQuery, method, uri string, p params) (any, *rpcError) {
	path := filePath(uri)
	family := language(path)
	if family == "lexical" {
		members, failure := s.memberLocations(ctx, method, uri, p, load)
		if failure != nil {
			return nil, failure
		}
		if members != nil {
			return members.sites, nil
		}
		if sites, ok := sourceLocations(ctx, s.syntax, load, method, uri, p.Position); ok {
			return sites, nil
		}
	}
	switch method {
	case "textDocument/typeDefinition":
		switch family {
		case "go":
			return s.goIndex.TypeDefinition(uri, p.Position), nil
		case "jvm":
			return s.jvm.TypeDefinition(uri, p.Position), nil
		}
		return nil, nil
	case "textDocument/implementation":
		switch family {
		case "go":
			return s.goIndex.Implementations(uri, p.Position), nil
		case "jvm":
			return s.jvm.Implementations(uri, p.Position), nil
		}
		return nil, nil
	case "textDocument/references":
		return s.references(ctx, uri, p.Position, p.Context.IncludeDeclaration), nil
	case "textDocument/declaration":
		switch sourceLanguage(path) {
		case "c":
			return s.syntax.Declaration(uri, p.Position), nil
		case "cpp", "rust":
			return nil, nil // Only a provider can identify the distinct declaration.
		}
	}
	return s.definition(load, uri, p.Position), nil
}

func (q *loadQuery) prepareSnapshot(method, path string, at protocol.Position) {
	lang := language(path)
	if method == "textDocument/diagnostic" {
		q.diagnosticInputs(path, at)
		return
	}
	if method == "oneLsp/referencesWithCoverage" && lang == "jvm" {
		q.all("jvm")
		return
	}
	if q.buildFiles(path, at) {
		if method == "textDocument/typeDefinition" && q.jvm.LocalTypeNeedsSources(fileURI(path), at) {
			q.dependencies(path, at)
		}
		return
	}
	switch method {
	case "textDocument/references", "oneLsp/referencesWithCoverage":
		if method == "textDocument/references" && q.selectCallers(path, at) {
			return
		}
		if lang == "lexical" {
			q.lexicalReferences(path)
		} else {
			q.all(lang)
		}
	case "textDocument/implementation":
		if lang == "lexical" {
			q.load(path)
			q.lexicalCallers(method, path, at)
		} else {
			q.all(lang)
		}
	case "textDocument/typeDefinition":
		q.load(path)
		if lang == "lexical" {
			q.lexicalType(path)
		} else {
			q.dependencies(path, at)
		}
	case "textDocument/declaration":
		switch sourceLanguage(path) {
		case "c":
			q.cDeclaration(path, at)
			return
		case "cpp":
			q.imports(path)
			return
		}
		fallthrough
	case "textDocument/definition":
		if lang != "jvm" || !q.directJVM(path, at) {
			q.dependencies(path, at)
		}
	}
}

func (s *snapshot) references(ctx context.Context, uri string, at protocol.Position, include bool) []protocol.Location {
	switch language(filePath(uri)) {
	case "lexical":
		return s.syntax.References(ctx, uri, at, include)
	case "go":
		return s.goIndex.References(uri, at, include)
	default:
		return s.jvm.References(uri, at, include)
	}
}

func (s *snapshot) definition(load *loadQuery, uri string, at protocol.Position) []protocol.Location {
	switch language(filePath(uri)) {
	case "lexical":
		return s.syntax.Definition(uri, at)
	case "go":
		return s.goIndex.Definition(uri, at)
	}
	return load.jvmDefinition(s.jvm, uri, at, s.peek)
}

func (s *snapshot) diagnostic(ctx context.Context, rel, prev string) (any, *rpcError) {
	uri := s.uri(rel)
	var version *int
	if v, ok := s.open[rel]; ok {
		version = &v
	}
	if typedSource(rel) && language(rel) != "go" {
		check, items, ok, failure := s.sourceDiagnostics(ctx, uri)
		if failure != nil {
			return nil, failure
		}
		if ok {
			return checkedReport(version, prev, check, items), nil
		}
	}
	return diagnosticReport(uri, prev, version, s.manifest, s.goIndex, s.jvm, s.syntax), nil
}

// Load only a discovered name, through the revision's original root handle.
// In particular never use the workspace disk reader or follow a host import.
func (s *snapshot) load(path string) {
	rel, err := filepath.Rel(s.root, path)
	rel = filepath.ToSlash(rel)
	if err != nil || !s.disk[rel] {
		return
	}
	if _, open := s.open[rel]; open {
		return
	}
	delete(s.unavailable, rel)
	if err := s.read(rel); err != nil {
		if s.blobs != nil {
			if s.unavailable == nil {
				s.unavailable = make(map[string]bool)
			}
			s.unavailable[rel] = true
		}
		s.manifest.mark(path, protocol.Failed)
		log.Printf("snapshot load: %v", err)
	}
}

func (s *snapshot) stats() serverStatus {
	return serverStatus{coverage: s.manifest.status(), ServerVersion: Version,
		Files: s.goIndex.FileCount() + s.jvm.FileCount() + s.syntax.FileCount(), StartupMS: s.startupMS}
}

func (s *snapshot) progress(phase string, done, total int) {
	if p := s.reporter; p != nil && p.due(phase) {
		p.send(indexProgress{s.stats(), phase, done, total, 1, 1})
	}
}
