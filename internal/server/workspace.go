package server

import (
	"context"
	"errors"
	"io/fs"
	"log"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/deps"
	"github.com/polymorphicat/one-lsp/internal/golang"
	"github.com/polymorphicat/one-lsp/internal/indexcache"
	"github.com/polymorphicat/one-lsp/internal/jar"
	"github.com/polymorphicat/one-lsp/internal/jvm"
	"github.com/polymorphicat/one-lsp/internal/lexical"
	"github.com/polymorphicat/one-lsp/internal/protocol"
	"github.com/polymorphicat/one-lsp/internal/rpc"
	"github.com/polymorphicat/one-lsp/internal/rust"
)

type document struct {
	parseState protocol.ParseState
	URI        string `json:"uri"`
	Text       string `json:"text"`
	Version    int    `json:"version"`
}

type engine interface {
	RPCFile(string) rpc.File
	Definition(string, protocol.Position) []protocol.Location
	References(string, protocol.Position, bool) []protocol.Location
	Implementations(string, protocol.Position) []protocol.Location
	Hover(string, protocol.Position) *protocol.Hover
	Complete(string, string, protocol.Position) []protocol.Completion
	Symbols(string, string) []protocol.SymbolInfo
	DocumentSymbols(string) []*protocol.DocumentSymbol
	PrepareCalls(string, protocol.Position) []protocol.CallItem
	Calls(protocol.CallItem, bool) []protocol.Call
}

func (w *workspace) engine(uri string) engine {
	if strings.HasSuffix(uri, ".go") {
		return w.goIndex
	}
	return w.index
}

type workspace struct {
	rust        rust.Engine
	manifest    *manifest
	pool        *Pool
	leases      map[string]indexcache.Key
	reused      int
	ctx         context.Context
	languages   []string
	cache       *indexcache.Cache
	cacheFailed bool
	seen        map[string]indexcache.Key
	startupMS   int64
	reporter    *progressReporter
	graph       *rpc.Graph
	goIndex     *golang.Index
	goOutputs   map[string]bool
	syntax      *lexical.Index
	index       *jvm.Index
	open        map[string]document
	roots       []string
	reports     map[string]ClasspathReport
}

func fileURI(path string) string { return protocol.FileURI(path) }
func filePath(uri string) string { return protocol.FilePath(uri) }
func canonical(uri string) string {
	if p := filePath(uri); p != "" {
		return fileURI(p)
	}
	return uri
}

func ignored(name string) bool {
	switch name {
	case ".git", ".idea", ".gradle", ".kotlin", "build", "target", "out", "node_modules", ".go", ".venv", "__pycache__", ".tox", ".mypy_cache", ".pytest_cache":
		return true
	}
	return false
}

func (w *workspace) scan(uri string) {
	root := filePath(uri)
	if root == "" {
		return
	}
	if w.goIndex == nil {
		w.goIndex = golang.New()
	}
	if w.graph == nil {
		w.graph = rpc.New(nil, w.index, w.goIndex)
	}
	w.graph.Root(root)
	if w.syntax != nil {
		w.syntax.AddRoot(root)
	}
	var stale map[string]indexcache.Key
	rescan := slices.Contains(w.roots, root)
	if rescan {
		stale = maps.Clone(w.seen)
		maps.DeleteFunc(w.goOutputs, func(dir string, _ bool) bool {
			rel, err := filepath.Rel(root, dir)
			return err == nil && filepath.IsLocal(rel)
		})
	} else {
		w.roots = append(w.roots, root)
	}
	w.refreshCompilation(root)
	if !w.manifest.lazy() || rescan {
		w.reloadClasspath(root)
	}
	var missing map[string]bool
	if w.manifest != nil && rescan {
		missing = make(map[string]bool)
		for path := range w.manifest.files {
			if rel, err := filepath.Rel(root, path); err == nil && filepath.IsLocal(rel) {
				missing[path] = true
			}
		}
	}
	var files []string
	w.progress("discover", 0, 0)
	var packageDirs []string
	visit := func(path string, d fs.DirEntry, err error) error {
		if w.ctx != nil && w.ctx.Err() != nil {
			return fs.SkipAll
		}
		if err != nil {
			log.Print(err)
			return nil
		}
		if d.IsDir() && path != root && ignored(d.Name()) {
			if w.enabled("go") && goPackageDir(d.Name()) {
				packageDirs = append(packageDirs, path)
			}
			return filepath.SkipDir
		}
		if d.Type().IsRegular() && w.tracks(path) {
			if stale != nil {
				delete(stale, fileURI(path))
			}
			if source(path) {
				w.manifest.discover(path)
				delete(missing, path)
				if w.manifest.lazy() && !rescan {
					w.progress("discover", len(w.manifest.files), 0)
					return nil
				}
			}
			if w.reporter == nil || !source(path) {
				w.reload(fileURI(path))
			} else {
				files = append(files, path)
				w.progress("discover", len(files), 0)
			}
		}
		return nil
	}
	_ = filepath.WalkDir(root, visit)
	// A directory such as build/ sorts before the enclosing go.mod.
	for _, dir := range packageDirs {
		if w.ctx != nil && w.ctx.Err() != nil {
			return
		}
		w.visitGoPackage(dir, visit)
	}
	if w.ctx != nil && w.ctx.Err() != nil {
		return
	}
	for path := range missing {
		name := fileURI(path)
		if _, open := w.open[name]; !open {
			w.manifest.forget(path)
			w.remove(name)
			delete(stale, name)
		}
	}
	for name := range stale {
		if _, open := w.open[name]; !open && strings.HasPrefix(name, strings.TrimSuffix(uri, "/")+"/") {
			w.remove(name)
		}
	}
	for i, path := range files {
		if w.ctx != nil && w.ctx.Err() != nil {
			return
		}
		w.progress("sources", i, len(files))
		w.reload(fileURI(path))
	}
}

// Only open buffers keep full text. Watcher events must not overwrite an
// unsaved edit. Closing a buffer restores the on-disk state, including deletes.
// Returns the exact disk bytes installed, or nil if unavailable.
func (w *workspace) reload(uri string) []byte {
	if _, ok := w.open[uri]; ok {
		return nil
	}
	path := filePath(uri)
	if root := w.compilationRoot(path); root != "" {
		w.refreshCompilation(root)
		return nil
	}
	if w.tracks(path) && w.inScope(path) {
		data, err := readInput(path)
		if err == nil {
			key := fileKey(path, data)
			if w.seen[uri] == key {
				return data
			}
			var state protocol.ParseState
			state, err = w.indexDisk(uri, data, key)
			if err == nil {
				w.manifest.markSource(path, state, data)
				if state == protocol.Failed {
					// An invalid Go file drops its previous declarations. Reverting
					// to the last valid bytes must re-install them.
					delete(w.seen, uri)
					return nil
				}
				w.remember(uri, key)
				return data
			}
		}
		if errors.Is(err, os.ErrNotExist) {
			w.manifest.forget(path)
		} else {
			w.manifest.mark(path, protocol.Failed)
		}
		if !errors.Is(err, os.ErrNotExist) && !errors.Is(err, os.ErrInvalid) {
			log.Print(err)
		}
	} else {
		w.manifest.forget(path)
	}
	w.remove(uri)
	return nil
}

func (w *workspace) remove(uri string) {
	w.release(uri)
	delete(w.seen, uri)
	if w.graph != nil {
		w.graph.Update(uri, rpc.File{})
	}
	path := filePath(uri)
	switch {
	case dartConfig(path):
		w.syntax.DartConfig(path, nil)
	case tsConfig(path):
		w.manifest.setTSConfig(path, false)
		return
	case filepath.Base(path) == "Cargo.lock":
		return
	case filepath.Base(path) == "Cargo.toml":
		w.syntax.Cargo(path, nil)
		if w.manifest != nil {
			w.manifest.prepared = nil
			w.manifest.lastSearch = nil
		}
	case gradleCatalog(path):
		w.index.RemoveCatalog(uri)
	case goConfig(path):
		w.manifest.resetGoGraph()
		w.goIndex.Config(path, nil)
		w.refreshGoPackages(path)
	case strings.HasSuffix(uri, ".go"):
		w.goIndex.Remove(uri)
	case language(path) == "lexical":
		if w.syntax != nil {
			w.syntax.Remove(uri)
		}
	default:
		w.index.Remove(uri)
	}
}

func (w *workspace) indexFile(uri string, data []byte, open bool, key indexcache.Key) (protocol.ParseState, error) {
	state := protocol.Parsed
	path := filePath(uri)
	switch {
	case dartConfig(path):
		w.syntax.DartConfig(path, data)
		return state, nil
	case tsConfig(path):
		w.manifest.setTSConfig(path, true)
		return state, nil
	case filepath.Base(path) == "Cargo.lock":
		return state, nil
	case filepath.Base(path) == "Cargo.toml":
		w.syntax.Cargo(path, data)
		if w.manifest != nil {
			w.manifest.prepared = nil
			w.manifest.lastSearch = nil
		}
		return state, nil
	case gradleCatalog(path):
		return w.index.UpdateCatalog(uri, data), nil
	case goConfig(path):
		w.manifest.resetGoGraph()
		w.goIndex.Config(path, data)
		w.refreshGoPackages(path)
		return state, nil
	case language(path) == "lexical":
		if !open && w.manifest != nil && w.manifest.tsProject != nil && sourceLanguage(path) == "typescript" {
			if p := w.manifest.tsProject.program; p != nil {
				idx := lexical.ScriptIndex{Index: w.syntax, Project: p}
				return w.indexSource(idx, uri, data, open, key)
			}
		}
		return w.indexSource(w.syntax, uri, data, open, key)
	case language(path) == "go":
		if open {
			state = w.goIndex.Update(uri, data, true)
		} else {
			state = w.goIndex.UpdateDisk(uri, data, w.cache, key)
		}
	default:
		var err error
		state, err = w.indexSource(w.index, uri, data, open, key)
		if err != nil {
			return state, err
		}
	}
	if w.graph != nil {
		w.graph.Update(uri, w.engine(uri).RPCFile(uri))
	}
	return state, nil
}

// Rust and TypeScript must select the same root for nested workspaces.
func containingRoot(roots []string, path string) string {
	var best string
	for _, root := range roots {
		if rel, err := filepath.Rel(root, path); err == nil && filepath.IsLocal(rel) && len(root) > len(best) {
			best = root
		}
	}
	return best
}

func (w *workspace) inScope(path string) bool {
	for _, root := range w.roots {
		rel, err := filepath.Rel(root, path)
		if err != nil || !filepath.IsLocal(rel) {
			continue
		}
		skip := false
		parts := strings.Split(rel, string(filepath.Separator))
		for i, part := range parts {
			if ignored(part) {
				if directGoPackage(parts, i) && w.goOutputs[filepath.Dir(path)] {
					continue
				}
				skip = true
				break
			}
		}
		if !skip {
			return true
		}
	}
	return false
}

// Build inputs can be synchronized without being indexed as source files.
func (w *workspace) syncs(path string) bool {
	if filepath.Base(path) == compileCommands {
		return w.compilationRoot(path) != ""
	}
	if tsConfig(path) || cargoConfig(path) || dartConfig(path) {
		return w.tracks(path) && w.inScope(path)
	}
	return w.accepts(path)
}

func (w *workspace) update(d document) {
	path := filePath(d.URI)
	if _, open := w.open[d.URI]; !open && strings.HasSuffix(path, ".go") {
		w.watchGoPackage(path)
	}
	if !w.syncs(path) {
		return
	}
	if root := w.compilationRoot(path); root != "" {
		w.open[d.URI] = d
		w.refreshCompilation(root)
		d.parseState = w.syntax.CompilationState(root)
		w.open[d.URI] = d
		return
	}
	state, err := w.indexFile(d.URI, []byte(d.Text), true, indexcache.Key{})
	if err != nil {
		w.remove(d.URI)
		log.Print(err)
	}
	w.manifest.mark(path, state)
	d.parseState = state
	w.open[d.URI] = d
}

type ClasspathReport struct {
	catalogBytes uint64
	Tool         string   `json:"tool,omitempty"`
	Modules      int      `json:"modules,omitempty"`
	Jars         int      `json:"jars"`
	Classes      int      `json:"classes"`
	Missing      []string `json:"missing"`
	Issues       []string `json:"issues"`
}

func (w *workspace) reloadClasspath(root string) {
	if !w.jvmEnabled() {
		return
	}
	if w.reports == nil {
		w.reports = map[string]ClasspathReport{}
	}
	w.progress("dependencies", 0, 0)
	result := deps.Resolve(root)
	report := ClasspathReport{Missing: result.Missing, Issues: result.Errors}
	catalog := jar.New()
	for i, path := range result.Jars {
		w.progress("jars", i, len(result.Jars))
		if err := catalog.AddCached(path, w.cache); err != nil {
			report.Issues = append(report.Issues, path+": "+err.Error())
			continue
		}
		report.Jars++
	}
	report.Classes = catalog.Len()
	report.catalogBytes = catalog.IndexBytes()
	if result.Build == nil {
		w.index.SetClasspath(fileURI(root), catalog)
	} else {
		report.Tool, report.Modules = result.Build.Tool, len(result.Build.Modules)
		scopes := map[string]*jar.Catalog{fileURI(root): catalog.View(nil)}
		for _, m := range result.Build.Modules {
			main := catalog.View(m.Main)
			scopes[fileURI(m.Dir)] = main
			test := main
			if !slices.Equal(m.Main, m.Test) {
				test = catalog.View(m.Test)
				for _, set := range []string{"test", "jvmTest", "commonTest", "integrationTest", "androidTest"} {
					scopes[fileURI(filepath.Join(m.Dir, "src", set))] = test
					scopes[fileURI(filepath.Join(m.Dir, set))] = test
				}
			}
			for _, set := range m.Sets {
				view := main
				if slices.Equal(set.Jars, m.Test) {
					view = test
				} else if !slices.Equal(set.Jars, m.Main) {
					view = catalog.View(set.Jars)
				}
				for _, dir := range set.Dirs {
					if rel, err := filepath.Rel(root, dir); err == nil && filepath.IsLocal(rel) {
						scopes[fileURI(dir)] = view
					}
				}
			}
		}
		w.index.SetClasspaths(fileURI(root), scopes)
	}
	w.reports[fileURI(root)] = report
}

func buildInput(path string) bool {
	return deps.IsBuildInput(path) || filepath.Ext(path) == ".jar" || filepath.Ext(path) == ".aar"
}
