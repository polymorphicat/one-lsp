package golang

import (
	"bytes"
	"go/ast"
	"path/filepath"
	"slices"

	"github.com/polymorphicat/one-lsp/internal/footprint"
	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func (s *source) mayContain(h uint64) bool {
	return s.names[(h>>6)&31]&(1<<(h&63)) != 0 && s.names[(h>>38)&31]&(1<<((h>>32)&63)) != 0
}

// Load only manifest packages, including alternate local providers. A
// candidate that has no eligible files must not mask a vendor or replacement.
func (idx *Index) directResolver(loadDir func(string)) importResolver {
	loaded := make(map[string]bool)
	return memoResolver(func(root, path string) string {
		return idx.resolveWith(root, path, func(dir string) bool {
			if !loaded[dir] {
				loadDir(dir)
				loaded[dir] = true
			}
			return len(idx.dirs[dir]) != 0
		})
	})
}

// FunctionSource selects a possible exported package function. A method,
// a dot import, or a possible shadow needs the complete caller's type check.
// All production files in the exporting package must be loaded before
// verifying the candidate, even when the query starts on its declaration.
func (idx *Index) FunctionSource(path string, at protocol.Position, loadDir func(string)) (string, string) {
	src := idx.files[path]
	if src == nil {
		return "", ""
	}
	if src.variant == production {
		for _, item := range src.outline {
			if item.Kind == 12 && ast.IsExported(item.Name) && item.Selection.Contains(at) {
				return path, item.Name
			}
		}
	}
	if idx.alreadyChecked(src) {
		if b := idx.at(protocol.FileURI(path), at); b != nil && idx.functionDir(b.obj) != "" {
			return idx.fset.File(b.obj.Pos()).Name(), b.obj.Name()
		}
		return "", ""
	}
	if len(src.imports) == 0 {
		return "", ""
	}
	dir, name := idx.selectedImport(src, at, idx.directResolver(loadDir))
	if dir != "" {
		if target := idx.functionOutline(dir, name); target != nil {
			return protocol.FilePath(target.URI), name
		}
	}
	return "", ""
}

// VerifiedFunction checks the package scope after loading its dependencies.
func (idx *Index) VerifiedFunction(path, name string) bool {
	dir := filepath.Dir(path)
	fn := idx.exportedFunction(dir, name)
	return fn != nil && idx.functionDir(fn) == dir
}

// Retain only the last function's direct selector spans, never its syntax
// trees or source bytes. Installs, removals and config changes clear this
// per-index cache. Each lookup still validates the indexed content digest.
type functionCallers struct {
	target, name string
	hits         map[*source][]protocol.Location
	bytes        uint64
}

func (c *functionCallers) remember(src *source, hits []protocol.Location) {
	size := footprint.Size[*source]() + footprint.Size[[]protocol.Location]() + footprint.Slice(hits)
	if len(hits) != 0 {
		size += uint64(len(hits[0].URI))
	}
	if c.bytes+size <= 1<<20 {
		c.hits[src] = hits
		c.bytes += size
	}
}

// HasFunctionCallers tracks index changes (including module configuration)
// independently of the server's pending-file scan.
func (idx *Index) HasFunctionCallers(target, name string) bool {
	return idx.callers != nil && idx.callers.target == target && idx.callers.name == name
}

// PrepareFunctionCallers identifies the caller packages which require a
// type check. An external use of a package-level function always imports
// its package in the same file, including when stored as a function value.
func (idx *Index) PrepareFunctionCallers(target, name string, loadDir, loadImports func(string), cancelled func() bool) {
	idx.callers = nil
	var candidates []*source
	var checks []string
	h := identifierHash(name)
	resolve := idx.queryResolver()
	for _, src := range idx.files {
		if cancelled() {
			return
		}
		if !src.mayContain(h) {
			continue
		}
		dir := filepath.Dir(src.path)
		if dir == target {
			if src.variant != production {
				checks = append(checks, src.path)
			}
			continue
		}
		root := idx.module(dir)
		if !slices.ContainsFunc(src.imports, func(path string) bool { return resolve(root, path) == target }) {
			continue
		}
		if data := src.selectorSource(); data == nil {
			checks = append(checks, src.path)
		} else if bytes.Contains(data, []byte(name)) {
			candidates = append(candidates, src)
		}
	}
	// Materialize direct providers before checking import names and aliases.
	// Do not mutate the source set while iterating over it above.
	for _, path := range checks {
		loadImports(path)
	}
	direct := idx.directResolver(loadDir)
	for _, src := range candidates {
		if cancelled() {
			return
		}
		root := idx.module(filepath.Dir(src.path))
		for _, path := range src.imports {
			direct(root, path)
		}
	}
	idx.callers = &functionCallers{
		target: target, name: name, hits: make(map[*source][]protocol.Location),
		bytes: footprint.Size[functionCallers]() + uint64(len(target)+len(name)),
	}
	resolve = idx.queryResolver()
	for _, src := range candidates {
		if cancelled() {
			idx.callers = nil
			return
		}
		if hits, ok := idx.qualifiedUses(src, target, name, resolve); !ok {
			// Loading an ambiguous caller can invalidate any earlier results.
			loadImports(src.path)
			resolve = idx.queryResolver()
		} else if idx.callers != nil {
			idx.callers.remember(src, hits)
		}
	}
}

// ReferenceName returns the spelling required at a physical use of the
// resolved Go object. Generated and unresolved names require a full search.
func (idx *Index) ReferenceName(uri string, at protocol.Position) string {
	b := idx.at(uri, at)
	if b == nil || b.obj == nil || !b.obj.Pos().IsValid() {
		return ""
	}
	return b.obj.Name()
}

// ReferencePackages includes already-loaded sources, in particular changed
// overlays. A filter hit alone never proves that two names denote the same
// object. The value tells the loader whether the test variant is needed.
func (idx *Index) ReferencePackages(name string) map[string]bool {
	dirs := make(map[string]bool)
	h := identifierHash(name)
	for path, src := range idx.files {
		if !src.mayContain(h) {
			continue
		}
		dir := filepath.Dir(path)
		dirs[dir] = dirs[dir] || src.variant != production
	}
	return dirs
}
