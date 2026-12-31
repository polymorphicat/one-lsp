package server

import (
	"bytes"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/golang"
	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func (q *loadQuery) loadGoDir(dir string, tests bool) {
	for _, f := range slices.Clone(q.dirs[dir]) {
		if language(f) == "go" && (tests || !strings.HasSuffix(f, "_test.go")) {
			q.load(f)
		}
	}
}

// Small workspaces retain exhaustive loading: the extra source scan and
// direct package probes are only worthwhile for larger dependency graphs.
func (q *loadQuery) goFunction(path string, at protocol.Position, references bool) bool {
	if len(q.files) < 512 || q.peek == nil || !q.known(path) || q.loaded == len(q.files) {
		return false
	}
	q.load(path)
	loadDir := func(dir string) { q.loadGoDir(dir, false) }
	target, name := q.goIndex.FunctionSource(path, at, loadDir)
	if target == "" || q.cancelled() {
		return false
	}
	q.dependencies(target, protocol.Position{})
	if q.failed > 0 || !q.goIndex.VerifiedFunction(target, name) {
		return false
	}
	if !references {
		return true
	}

	// Methods, fields and interface calls are deliberately excluded above.
	// An import alias can change the qualifier, never the function name.
	search := q.lastSearch
	if search == nil || search.path != target || search.name != name {
		q.goCandidates(name)
	} else if search.ready && q.goIndex.HasFunctionCallers(filepath.Dir(target), name) {
		return true
	}
	if q.cancelled() {
		return true
	}
	q.goIndex.PrepareFunctionCallers(filepath.Dir(target), name, loadDir, func(caller string) {
		q.dependencies(caller, protocol.Position{})
	}, q.cancelled)
	q.rememberSearch(&callerSearch{path: target, name: name})
	return true
}

// Auto-imports use the session manifest even before any other package is open.
func (q *loadQuery) goImportLoader() *golang.ImportLoader {
	if q == nil {
		return nil
	}
	production := func(path string) bool {
		return language(path) == "go" && !strings.HasSuffix(path, "_test.go")
	}
	return &golang.ImportLoader{
		Directories: maps.Keys(q.dirs),
		Known: func(dir string) bool {
			return slices.ContainsFunc(q.dirs[dir], production)
		},
		Load: func(dir string) bool {
			if q.cancelled() {
				return false
			}
			q.goImportDir(dir, false)
			return !q.cancelled() && !slices.ContainsFunc(q.dirs[dir], func(path string) bool {
				return production(path) && q.pending(path)
			})
		},
	}
}

// A method or field can reach a caller through an alias, an embedding or a
// return type from another package. Start with the required name and load the
// union of the candidate package graphs. Only go/types can confirm each use.
func (q *loadQuery) goReferences(path string, at protocol.Position) bool {
	if q.peek == nil || len(q.files) < 512 || !q.known(path) || q.failed != 0 || q.loaded == len(q.files) {
		return false
	}
	q.dependencies(path, at)
	name := q.goIndex.ReferenceName(fileURI(path), at)
	if name == "" || q.failed != 0 {
		return false
	}
	q.goCandidates(name)
	if q.cancelled() {
		return true
	}
	q.goImportSet(q.goIndex.ReferencePackages(name))
	return q.failed == 0
}

func (q *loadQuery) goCandidates(name string) {
	key := symbolScan{scope: "go", word: name}
	if q.symbolScans[key] {
		return
	}
	word := []byte(name)
	folded := bytes.ToLower(word)
	var scratch []byte
	candidates := q.scanCandidates(func(path string) bool {
		return language(path) == "go" && q.symbolHints[path].mayContain(folded)
	}, func(path string, data []byte) bool {
		if containsIdentifier(data, word) {
			return true
		}
		if q.needSymbolHint(path) {
			scratch = foldedSource(scratch[:0], data)
			q.saveSymbolHint(path, scratch)
		}
		return false
	})
	q.loadFiles(candidates)
	q.rememberSymbolScan(key)
}

// Roots may share thousands of dependencies. Check each directory once and
// include tests only for packages that contain a matching test source.
func (q *loadQuery) goImportSet(roots map[string]bool) {
	if len(roots) == 0 {
		return
	}
	known := func(dir string) bool {
		return slices.ContainsFunc(q.dirs[dir], func(p string) bool { return language(p) == "go" })
	}
	var complete []string
	q.walk("", func(dir string) []string {
		if dir == "" {
			return slices.Sorted(maps.Keys(roots))
		}
		tests := roots[dir]
		if all, ok := q.goReady[dir]; ok && (all || !tests) {
			return nil
		}
		complete = append(complete, dir)
		q.loadGoDir(dir, tests)
		return q.goIndex.LocalImports(dir, tests, known)
	})
	if q.cancelled() || q.failed != 0 || len(complete) == 0 {
		return
	}
	if q.goReady == nil {
		q.goReady = make(map[string]bool)
	}
	for _, dir := range complete {
		q.goReady[dir] = roots[dir]
	}
}

func (m *manifest) resetGoGraph() {
	if m == nil {
		return
	}
	m.goReady = nil
	m.prepared = nil
	m.lastSearch = nil
}
