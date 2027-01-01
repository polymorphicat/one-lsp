package server

import (
	"path/filepath"
	"strings"

	tsbridge "github.com/microsoft/typescript-go/one-lsp-bridge"
)

// If an unrelated barrel filled the first graph, let the receiver and its
// base classes reserve inputs before module traversal. This is one read-only
// retry. Both graphs use the same revision, roots and byte limit. Never use
// a spelling match as a destination or cache a partial second graph.
func (v *typeView) retryTSDefinition(in *tsInput, name, text, member string, q tsbridge.MemberQuery) (tsbridge.MemberResult, bool) {
	const maxFiles = tsFileLimit + tsFileLimit/2
	graph, _ := v.tsBoundedGraph(in, name, text, maxFiles, tsInputLimit)
	if graph == nil || member == "" || in.ctx.Err() != nil {
		return tsbridge.MemberResult{}, false
	}
	q.Cache = nil
	q.ReserveImports = func(inspect tsbridge.ReceiverImports) {
		v.reserveTSReceiver(graph, name, member, inspect, maxFiles)
	}
	result, ok := tsbridge.Members(graph.ctx, []string{name}, graph.config, graph.files, graph.read, q)
	if graph.unavailable || graph.ctx.Err() != nil {
		return tsbridge.MemberResult{}, false
	}
	return result, ok
}

// Read hints within the manifest. Leave room for the compiler's own module
// resolution, including imports the lightweight scan cannot recognize.
func (v *typeView) reserveTSReceiver(in *tsInput, name, member string, inspect tsbridge.ReceiverImports, limit int) {
	budget := limit * 7 / 8
	seen := map[string]bool{name: true}
	var queue []string
	enqueue := func(dep string) {
		dep = filepath.ToSlash(dep)
		if dep == "" || seen[dep] || len(queue) >= budget || !in.files.Contains(dep) {
			return
		}
		seen[dep] = true
		queue = append(queue, dep)
	}
	reserve := func(root, word string) {
		resolve := v.syntax.ECMAImportResolver(filepath.FromSlash(root))
		direct, contextual := inspect(root, word)
		for _, spec := range direct {
			enqueue(resolve(spec))
		}
		for _, spec := range contextual {
			enqueue(resolve(spec))
		}
	}
	heritage := func(start, end int) {
		for i := start; i < len(queue) && i < end && in.ctx.Err() == nil; i++ {
			path := queue[i]
			if text, ok := in.read(path); ok && strings.Contains(text, "extends") {
				reserve(path, "")
			}
		}
	}
	// Process the inferred receiver and callback context first. Bound the
	// number of heritage files that need a full parse, leaving at least
	// half of the graph for lighter import scans and ordinary resolution.
	reserve(name, member)
	heritage(0, limit/8)
	first := len(queue)
	for _, dep := range v.syntax.Dependencies(filepath.FromSlash(name), v.manifest.known) {
		enqueue(dep)
	}
	heritage(first, limit*5/12)
	for i := 0; i < len(queue) && len(in.loaded) < budget && in.ctx.Err() == nil; i++ {
		path := queue[i]
		text, ok := in.read(path)
		if !ok {
			continue
		}
		deps, _ := v.syntax.ECMAImportHints(filepath.FromSlash(path), []byte(text))
		for _, dep := range deps {
			enqueue(dep)
		}
	}
}
