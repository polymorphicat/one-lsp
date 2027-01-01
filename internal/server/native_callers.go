package server

import (
	"bytes"
	"path/filepath"
	"slices"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/lexical"
	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func nativeLeaf(key string) string {
	if i := strings.LastIndex(key, "::"); i >= 0 {
		return key[i+2:]
	}
	return key
}

// Derive a conservative reverse include graph for this spelling. Basenames
// deliberately collapse all search directories: duplicates, CMake paths and
// competing declarations still go through the regular include resolver.
// Only skip branches with no possible route to a matching declaration.
func (q *loadQuery) nativeCandidates(path, key string, search *callerSearch) ([]string, map[string]bool) {
	related := q.syntax.RelatedFiles(path)
	caller := lexical.NativeCallerFilter(path, key)
	leaf := nativeLeaf(key)
	needle := []byte(leaf)
	parents := map[string][]string{}
	// Bound transient graph memory for generated include forests. If
	// exhausted, preserve all callers and take the usual full traversal.
	budget := 4 << 20
	edges := func(parent string) func(string) {
		return func(child string) {
			budget -= 96 + len(child)
			if budget >= 0 {
				parents[child] = append(parents[child], parent)
			}
		}
	}
	needed := map[string]bool{}
	var queue []string
	mark := func(base string) {
		if !needed[base] {
			needed[base] = true
			queue = append(queue, base)
		}
	}
	header := func(p string) bool {
		switch filepath.Ext(p) {
		case ".h", ".hpp", ".hh", ".hxx", ".H":
			return true
		}
		return false
	}
	// Retain the pending edges of one reverse search. An overlay may add
	// a new route through an untouched header. Combine immutable hints
	// with live edges without re-reading the disk or retaining old buffers.
	var roots []string
	var pending map[string][]string
	if search != nil {
		pending = search.hints
	}
	if pending == nil {
		roots = q.scanCandidates(func(p string) bool {
			return (search != nil || header(p)) && related(p)
		}, func(p string, data []byte) bool {
			if budget >= 0 && header(p) {
				base := filepath.Base(p)
				if bytes.Contains(data, needle) || !lexical.HeaderIncludes(p, data, edges(base)) {
					// An empty include basename cannot refer to a file.
					edges(base)("")
				}
			}
			return search != nil && caller(p, data)
		})
		if budget < 0 {
			return roots, nil
		}
		pending, parents = parents, make(map[string][]string)
		if search != nil {
			search.hints = pending
		}
	}
	for _, base := range pending[""] {
		mark(base)
	}
	// A peek failure must reach the normal file reader. Already loaded
	// files may contain unsaved definitions or changed include edges.
	for _, p := range roots {
		mark(filepath.Base(p))
	}
	for p := range q.files {
		if budget < 0 || q.cancelled() {
			return roots, nil
		}
		if (q.pending(p) && header(p)) || !related(p) {
			continue
		}
		base := filepath.Base(p)
		if !header(p) || !q.syntax.NativeHeaderIncludes(p, leaf, edges(base)) {
			mark(base)
		}
	}
	if budget < 0 {
		return roots, nil
	}
	for i := 0; i < len(queue); i++ {
		for _, parent := range pending[queue[i]] {
			mark(parent)
		}
		for _, parent := range parents[queue[i]] {
			mark(parent)
		}
	}
	return roots, needed
}

func (q *loadQuery) nativeWalk(target, key string, roots []string, needed map[string]bool) {
	// Namespace macros are consulted only in imported declarations.
	// A matching definition in a standalone translation unit may have an
	// enormous unrelated include closure of its own.
	imported := make(map[string]bool)
	q.walk(target, func(p string) []string {
		q.load(p)
		q.syntax.NativeConfigs(p, q.load)
		next := q.syntax.Dependencies(p, q.known)
		if needed != nil {
			next = slices.DeleteFunc(next, func(path string) bool { return !needed[filepath.Base(path)] })
			for _, child := range next {
				imported[child] = true
			}
		}
		if p == target {
			next = append(next, roots...)
		}
		return next
	})
	leaf := nativeLeaf(key)
	for p := range imported {
		if q.syntax.NativeNamespaceDependencies(p, leaf) {
			q.imports(p)
		}
	}
}

func (q *loadQuery) nativeDefinition(path string, at protocol.Position) bool {
	if q.peek == nil || len(q.files) < 32 {
		return false
	}
	key := q.syntax.LookupName(path, at)
	if key == "" {
		return false
	}
	// Distinguish a completed forward lookup from a reverse caller scan.
	const forward = "\x00include:"
	if search := q.lastSearch; search != nil && search.ready {
		if search.path == path && search.name == forward+key {
			return true
		}
		if target, name := q.syntax.NativeCallerKey(path, at); target == search.path && name == search.name {
			return true
		}
	}
	_, needed := q.nativeCandidates(path, key, nil)
	q.nativeWalk(path, key, nil, needed)
	q.rememberSearch(&callerSearch{path: path, name: forward + key})
	return true
}

func (q *loadQuery) nativeReferences(path string, at protocol.Position) bool {
	q.dependencies(path, at)
	if q.syntax.CPPNeedsCallers(path, at) {
		return false
	}
	target, key := q.syntax.NativeCallerKey(path, at)
	if key == "" {
		return target != ""
	}
	related := q.syntax.RelatedFiles(path)
	var roots []string
	var needed map[string]bool
	search := q.lastSearch
	fresh := search == nil || search.path != target || search.name != key
	if fresh {
		search = &callerSearch{path: target, name: key}
	} else if search.ready {
		return true
	} else {
		// Do not publish new hints until a cancellable scan succeeds.
		search = &callerSearch{path: target, name: key, hints: search.hints}
	}
	// A changed include may add or remove a whole branch. Recompute the
	// filter from live headers and pending files before walking the graph.
	if lexical.Family(path) == "native" {
		roots, needed = q.nativeCandidates(path, key, search)
	} else if fresh {
		roots = q.scanCandidates(related, lexical.NativeCallerFilter(path, key))
	}
	for caller := range q.files {
		if q.cancelled() {
			return true
		}
		if !q.pending(caller) && related(caller) && q.syntax.NativeMayRefer(caller, key) {
			roots = append(roots, caller)
		}
	}
	q.nativeWalk(target, key, roots, needed)
	q.rememberSearch(search)
	return true
}

// Even when a call resolves locally, a separate C declaration may be
// provided by a header. Search forward only, retaining the spelling filter.
func (q *loadQuery) cDeclaration(path string, at protocol.Position) {
	q.load(path)
	if q.syntax.LookupName(path, at) != "" && !q.nativeDefinition(path, at) {
		q.imports(path)
	}
}

func (q *loadQuery) cppSearch(path, name string, kind lexical.CPPDependency) bool {
	switch kind {
	case lexical.CPPFunctionBodies:
		return q.cppBodies(path, name)
	case lexical.CPPDerivedClasses:
		return q.cppHierarchy(path, name)
	case lexical.CPPArgumentHeaders:
		if q == nil {
			return true
		}
		// A member or macro can be declared in a header that never
		// mentions the caller's function name.
		q.imports(path)
		return !q.cancelled() && q.failed == 0
	}
	return false
}

// A definition can be in a source file that includes the selected
// header. Search in the reverse direction only after declaration lookup.
// Pending files use the spelling filter. Open files must use live exports.
func (q *loadQuery) cppBodies(header, key string) bool {
	return q.nativeBodies(header, key, (*lexical.Index).CPPBodyCandidate)
}

func (q *loadQuery) cBodies(header, key string) bool {
	return q.nativeBodies(header, key, (*lexical.Index).NativeMayRefer)
}

func (q *loadQuery) nativeBodies(header, key string, candidate func(*lexical.Index, string, string) bool) bool {
	if q == nil {
		return true
	}
	if q.loaded < len(q.files) {
		related := q.syntax.RelatedFiles(header)
		if q.peek == nil {
			q.expand(related)
		} else {
			roots, needed := q.nativeCandidates(header, key, &callerSearch{})
			for p := range q.files {
				if !q.pending(p) && related(p) && candidate(q.syntax, p, key) {
					roots = append(roots, p)
				}
			}
			q.nativeWalk(header, key, roots, needed)
		}
	}
	return !q.cancelled() && q.failed == 0
}

// A grandchild may mention only its direct parent. Follow reverse include
// edges, not just the original type's spelling. Candidate basenames can
// overestimate reachability. The exact graph and base bindings are checked
// in the lexical query, including late, conditional and shadowed includes.
func (q *loadQuery) cppHierarchy(header, owner string) bool {
	if q == nil {
		return true
	}
	if q.loaded >= len(q.files) {
		return !q.cancelled() && q.failed == 0
	}
	related := q.syntax.RelatedFiles(header)
	if q.peek == nil {
		q.lexicalReferences(header)
		return !q.cancelled() && q.failed == 0
	}
	parents := map[string][]string{}
	budget := 4 << 20
	edges := func(path string) func(string) {
		return func(base string) {
			budget -= 96 + len(base)
			if budget >= 0 {
				parents[base] = append(parents[base], path)
			}
		}
	}
	roots := q.scanCandidates(related, func(path string, data []byte) bool {
		return budget >= 0 && !lexical.HeaderIncludes(path, data, edges(path))
	})
	for path := range q.files {
		if q.cancelled() {
			return false
		}
		if budget < 0 {
			break
		}
		if !q.pending(path) && related(path) && !q.syntax.NativeHeaderIncludes(path, "", edges(path)) {
			roots = append(roots, path)
		}
	}
	if budget < 0 {
		q.lexicalReferences(header)
		return !q.cancelled() && q.failed == 0
	}
	roots = append(roots, header)
	for i := 0; i < len(roots); i++ {
		if q.cancelled() {
			return false
		}
		base := filepath.Base(roots[i])
		roots = append(roots, parents[base]...)
		delete(parents, base)
	}
	q.nativeWalk(header, owner, roots, nil)
	return !q.cancelled() && q.failed == 0
}
