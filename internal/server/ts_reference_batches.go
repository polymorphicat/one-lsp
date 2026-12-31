package server

import (
	"cmp"
	"hash/maphash"
	"path"
	"path/filepath"
	"slices"
	"strings"

	tsbridge "github.com/microsoft/typescript-go/one-lsp-bridge"
	"github.com/polymorphicat/one-lsp/internal/protocol"
)

type tsCaller struct {
	name string
	size int
}

// Candidate spellings never establish a binding. Check the session's current
// source, including overlays, and never mix two tsconfig resolution contexts.
func (v *typeView) tsCallerCandidates(in *tsInput, name, word string) []tsCaller {
	needle := []byte(word)
	hash := maphash.Bytes(tsWordSeed, needle)
	ascii := true
	for _, ch := range needle {
		if ch >= 128 {
			ascii = false
			break
		}
	}
	type project struct {
		dir string
		js  bool
	}
	projects := map[project]bool{}
	var matches []tsCaller
	for other := range in.files.Paths() {
		if in.ctx.Err() != nil {
			return nil
		}
		if other == name || tsConfig(other) {
			continue
		}
		p := filepath.FromSlash(other)
		if ascii && !v.manifest.tsWords[p].mayContain(hash) {
			continue
		}
		key := project{path.Dir(other), sourceLanguage(p) == "javascript"}
		same, checked := projects[key]
		if !checked {
			same = v.sameTSProject(in, other)
			projects[key] = same
		}
		if !same {
			continue
		}
		var data []byte
		if src, ok := in.loaded[other]; ok {
			data = []byte(src)
		} else {
			data = v.read(p)
		}
		v.manifest.rememberTSWords(p, data)
		if containsIdentifier(data, needle) {
			matches = append(matches, tsCaller{other, len(data)})
		}
	}
	// Keep related callers and their shared imports together.
	slices.SortFunc(matches, func(a, b tsCaller) int { return cmp.Compare(a.name, b.name) })
	return matches
}

// Start each graph at the declaration independently identified by the
// checker, not the active caller's imports. All graph-local results must
// resolve back to that same declaration before they can contribute sites.
func (v *typeView) tsReferenceBatches(in *tsInput, q tsbridge.MemberQuery, initial tsbridge.MemberResult) []tsbridge.Site {
	target := initial.ReferenceTarget
	text, found := in.loaded[target.Path]
	if !found || !v.sameTSProject(in, target.Path) {
		return initial.Sites
	}
	word, offset, valid := (&protocol.IdentifierCursor{Text: text}).Read(tsRange(target.Range))
	if !valid || word == "" {
		return initial.Sites
	}
	if cached := v.manifest.tsReferences; cached.valid(v, in, target, q.IncludeDeclaration) {
		return mergeTSSites(append(initial.Sites, cached.sites...))
	}
	v.manifest.tsReferences = nil
	pending := newTSReferenceCache(target, in.config, q.IncludeDeclaration)
	q.At, q.Offset = target.Range.Start, offset
	q.JavaScript = sourceLanguage(filepath.FromSlash(target.Path)) == "javascript"
	var cache tsbridge.CompletionCache
	if q.Cache != nil {
		cache = *q.Cache
	}
	q.Cache = &cache
	var sites []tsbridge.Site
	callers := v.tsCallerCandidates(in, target.Path, word)
	for len(callers) > 0 {
		if in.ctx.Err() != nil {
			return nil
		}
		graph, _ := v.tsGraph(in, target.Path, text)
		if graph == nil {
			return nil
		}
		roots := []string{target.Path}
		// Leave at least half the file budget for receiver types and other
		// dependencies. Always try the first caller even when it is large.
		room := tsInputLimit / 2
		for len(callers) > 0 && len(roots) < tsFileLimit/2 {
			c := callers[0]
			if len(roots) > 1 && c.size > room {
				break
			}
			callers = callers[1:]
			if _, ok := graph.read(c.name); ok {
				roots = append(roots, c.name)
				room -= c.size
			} else {
				pending = nil
			}
			if in.ctx.Err() != nil {
				return nil
			}
		}
		if len(roots) == 1 {
			continue
		}
		q.ReserveImports = func(bases tsbridge.BaseImports) {
			v.tsBatchImports(graph, roots, word, bases)
		}
		part, ok := tsbridge.Members(in.ctx, roots, graph.config, graph.files, graph.read, q)
		if graph.unavailable || part.ReferenceTarget != target {
			pending = nil
			continue
		}
		if ok {
			sites = append(sites, part.Sites...)
		}
		if pending != nil && !pending.remember(graph) {
			pending = nil
		}
	}
	if in.ctx.Err() != nil {
		return nil
	}
	sites = mergeTSSites(sites)
	if pending != nil && pending.save(sites) {
		v.manifest.tsReferences = pending
	}
	return mergeTSSites(append(initial.Sites, sites...))
}

func mergeTSSites(sites []tsbridge.Site) []tsbridge.Site {
	slices.SortFunc(sites, func(a, b tsbridge.Site) int {
		return cmp.Or(cmp.Compare(a.Path, b.Path),
			protocol.Compare(protocol.Position(a.Range.Start), protocol.Position(b.Range.Start)),
			protocol.Compare(protocol.Position(a.Range.End), protocol.Position(b.Range.End)))
	})
	return slices.Compact(sites)
}

// Reserve shared imports before compiler traversal can exhaust the budget
// down the first caller's side chain. Prefer types beside the declaration.
func (v *typeView) tsBatchImports(in *tsInput, roots []string, word string, bases tsbridge.BaseImports) {
	dir := path.Dir(roots[0])
	counts := map[string]int{}
	var modules, inherited []string
	for _, root := range roots {
		if in.ctx.Err() != nil {
			return
		}
		text := in.loaded[root]
		if strings.Contains(text, "extends") && strings.Contains(text, "."+word) {
			inherited = append(inherited, root)
		}
		deps, _ := v.syntax.ECMAImportHints(filepath.FromSlash(root), []byte(text))
		for _, dep := range deps {
			name := filepath.ToSlash(dep)
			if _, loaded := in.loaded[name]; loaded {
				continue
			}
			if counts[name] == 0 {
				modules = append(modules, name)
				if path.Dir(name) == dir {
					counts[name] = len(roots)
				}
			}
			counts[name]++
		}
	}
	// A this/super access can depend on several intervening base classes.
	// Reserve those edges before unrelated dependencies of the same source.
	for i := 0; i < len(inherited); i++ {
		if in.ctx.Err() != nil || in.limited || len(in.loaded) >= tsFileLimit*3/4 {
			break
		}
		name := inherited[i]
		if !strings.Contains(in.loaded[name], "extends") {
			continue
		}
		resolve := v.syntax.ECMAImportResolver(filepath.FromSlash(name))
		for _, spec := range bases(name) {
			if in.ctx.Err() != nil || in.limited || len(in.loaded) >= tsFileLimit*3/4 {
				break
			}
			dep := filepath.ToSlash(resolve(spec))
			if _, loaded := in.loaded[dep]; !loaded && dep != "" {
				if _, ok := in.read(dep); ok {
					inherited = append(inherited, dep)
				}
			}
		}
	}
	slices.SortFunc(modules, func(a, b string) int {
		return cmp.Or(cmp.Compare(counts[b], counts[a]), cmp.Compare(a, b))
	})
	for _, name := range modules {
		if in.ctx.Err() != nil || in.limited || len(in.loaded) >= tsFileLimit*7/8 {
			return
		}
		in.read(name)
	}
}
