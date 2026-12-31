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
		word := []byte(name)
		candidates := q.scanCandidates(func(f string) bool { return language(f) == "go" },
			func(_ string, data []byte) bool { return bytes.Contains(data, word) })
		q.loadFiles(candidates)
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
