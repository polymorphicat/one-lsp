package server

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"hash/maphash"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"

	tsbridge "github.com/microsoft/typescript-go/one-lsp-bridge"
	"github.com/polymorphicat/one-lsp/internal/protocol"
)

type tsCaller struct {
	name string
	size int
}

// A TypeScript method or field declaration cannot be the right-hand
// identifier of a dotted access. Skip these before parsing call-heavy files.
func tsNonAccessIndex(text, word []byte) int {
	for start := 0; start < len(text); {
		at := bytes.Index(text[start:], word)
		if at < 0 {
			break
		}
		at += start
		if at == 0 || text[at-1] != '.' {
			return at
		}
		start = at + len(word)
	}
	return -1
}

func tsCallerFilter(ctx context.Context, word string) func(string, bool, []byte) bool {
	needle := []byte(word)
	access, call := []byte("."+word), []byte(word+"(")
	// A speculative parser can allocate a full tree. Only overlap the
	// independent reads and filters, never two such trees in this search.
	var parser sync.Mutex
	return func(other string, declaration bool, data []byte) bool {
		index := bytes.Index
		if declaration {
			index = tsNonAccessIndex
		}
		if !containsScriptName(data, needle, index) {
			return false
		}
		// Obvious accesses need no speculative parse. For other spellings
		// use the compiler's own name table, including quoted property
		// names, destructuring patterns and names separated by trivia.
		if len(data) > tsInputLimit || !declaration && (bytes.Contains(data, access) || bytes.Contains(data, call)) {
			return true
		}
		parser.Lock()
		defer parser.Unlock()
		if ctx.Err() != nil {
			return false
		}
		if declaration {
			return tsbridge.MayImplementMember(other, string(data), word)
		}
		return tsbridge.MayReferTo(other, string(data), word)
	}
}

// Candidate spellings never establish a binding. Check the session's current
// source, including overlays, and never mix two tsconfig resolution contexts.
func (v *typeView) tsCallerCandidates(in *tsInput, name, word string, implementingMember bool) []tsCaller {
	matches, _ := v.scanTSCallers(in, name, word, implementingMember, nil)
	return matches
}

func (v *typeView) scanTSCallers(in *tsInput, name, word string, implementingMember bool, pending *tsReferenceCache) ([]tsCaller, *tsReferenceCache) {
	hash := maphash.String(tsWordSeed, word)
	ascii := true
	for _, ch := range word {
		if ch >= 128 {
			ascii = false
			break
		}
	}
	check := tsCallerFilter(in.ctx, word)
	type project struct {
		dir string
		js  bool
	}
	projects := map[project]bool{}
	var matches []tsCaller
	// A snapshot has immutable inputs. A live session can see disk changes
	// before the watcher, including a new use in a formerly unrelated file.
	live := v.projectReader != nil || v.checkDigest != nil
	batch := tsCallerReads{pending: pending}
	if v.projectReader != nil && len(v.manifest.files) >= tsCallerReadBatch && runtime.GOMAXPROCS(0) > 1 {
		batch.files = make([]tsCallerRead, 0, tsCallerReadBatch)
	}
	checkedFiles := 0
	for other := range in.files.Paths() {
		// This enumeration traverses the request's immutable list of names.
		// Give a queued lookup a turn even for long candidate scans.
		if checkedFiles%tsCallerReadBatch == 0 {
			matches = batch.flush(v, in, check, matches)
			if in.ctx.Err() != nil {
				return nil, nil
			}
			if v.betweenBatches != nil {
				v.betweenBatches()
			}
		}
		checkedFiles++
		if in.ctx.Err() != nil {
			return nil, nil
		}
		if other == name || tsConfig(other) {
			continue
		}
		p := filepath.FromSlash(other)
		if !live && ascii && !v.manifest.tsWords[p].mayContain(hash) {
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
		declaration := implementingMember && !key.js
		if batch.files != nil {
			batch.files = append(batch.files, tsCallerRead{
				input:       tsProjectInput{name: other, path: p},
				declaration: declaration, wantHint: v.manifest.wantsTSWords(p),
			})
			continue
		}
		// Snapshots have only their revision-bound serial reader.
		var data []byte
		if src, ok := in.loaded[other]; ok {
			data = []byte(src)
		} else {
			data = v.read(p)
		}
		v.manifest.rememberTSWords(p, data)
		if live && batch.pending != nil && (data == nil || !batch.pending.rememberDigest(other, sha256.Sum256(data))) {
			batch.pending = nil
		}
		if check(other, declaration, data) {
			matches = append(matches, tsCaller{other, len(data)})
		}
	}
	matches = batch.flush(v, in, check, matches)
	if in.ctx.Err() != nil {
		return nil, nil
	}
	// Keep related callers and their shared imports together.
	slices.SortFunc(matches, func(a, b tsCaller) int { return cmp.Compare(a.name, b.name) })
	return matches, batch.pending
}

// Start each graph at the declaration independently identified by the
// checker, not the active caller's imports. All graph-local results must
// resolve back to that same declaration before they can contribute sites.
func (v *typeView) tsReferenceBatches(in *tsInput, active string, q tsbridge.MemberQuery, initial tsbridge.MemberResult, admissionWord string) []tsbridge.Site {
	target := initial.ReferenceTarget
	text, found := in.loaded[target.Path]
	if !found || !v.sameTSProject(in, target.Path) {
		return initial.Sites
	}
	word, offset, valid := (&protocol.IdentifierCursor{Text: text}).Read(tsRange(target.Range))
	if !valid || word == "" {
		return initial.Sites
	}
	// Implementations need the same bounded caller search, but a different
	// set of answers. Never read or replace the reference cache for them.
	var pending *tsReferenceCache
	if q.Method == "textDocument/references" {
		cached := v.cachedTSReferences(func(c *tsReferenceCache) bool {
			return !c.cursorOnly && c.valid(v, in, target, q.IncludeDeclaration)
		})
		if cached != nil {
			return mergeTSSites(append(initial.Sites, cached.sites...))
		}
		pending = newTSReferenceCache(target, in.config, active, q)
	}
	if !initial.KeepReceiver {
		q.At, q.Offset = target.Range.Start, offset
		q.JavaScript = sourceLanguage(filepath.FromSlash(target.Path)) == "javascript"
	}
	var cache tsbridge.CompletionCache
	if q.Cache != nil {
		cache = *q.Cache
	}
	q.Cache = &cache
	var sites []tsbridge.Site
	// Do not repeat a failed admission for the same spelling. A different
	// resolved name or a usable project still gets the usual checked path.
	if pending != nil && !q.JavaScript && !initial.KeepReceiver && (word != admissionWord || v.manifest.tsProject != nil) {
		if extra, revision := v.projectReferences(in, target, q, word); revision != nil {
			// The bounded first pass can include adjacent files that are
			// excluded by tsconfig. Only keep actual sources of the program.
			project := v.manifest.tsProject.program
			initial.Sites = slices.DeleteFunc(initial.Sites, func(site tsbridge.Site) bool { return !project.HasSource(site.Path) })
			if pending.remember(in) && pending.save(extra, initial) {
				pending.cursorOnly = true
				pending.project = revision
				v.manifest.storeTSReferences(pending)
			}
			return mergeTSSites(append(initial.Sites, extra...))
		}
	}
	if in.staleProject {
		// The primary graph can also contain a caller that changed.
		// Neither cache nor merge those sites into the fallback.
		return nil
	}
	callers, pending := v.scanTSCallers(in, target.Path, word, initial.MemberImplementation, pending)
	keepActive := initial.KeepReceiver && active != target.Path
	if keepActive {
		callers = slices.DeleteFunc(callers, func(c tsCaller) bool { return c.name == active })
	}
	// At most one extra graph for callers missing their callback type.
	// Never replace an answer already proved in a regular batch.
	var deferred []tsCaller
	var retries []tsReceiverGroup
	for len(callers) > 0 || len(deferred) > 0 {
		rechecking := len(callers) == 0
		if rechecking {
			callers, deferred = deferred, nil
		}
		if v.betweenBatches != nil {
			v.betweenBatches()
		}
		if in.ctx.Err() != nil {
			return nil
		}
		graph, _ := v.tsGraph(in, target.Path, text)
		if graph == nil {
			return nil
		}
		roots := []string{target.Path}
		// Searching only the base declaration would also return overrides
		// of sibling classes. Retain the original typed access as query root.
		if keepActive {
			if _, ok := graph.read(active); !ok {
				return initial.Sites
			}
			roots = append(roots, active)
		}
		base := len(roots)
		// Leave at least half the file budget for receiver types and other
		// dependencies. Always try the first caller even when it is large.
		room := tsInputLimit / 2
		for len(callers) > 0 && len(roots) < tsFileLimit/2 {
			c := callers[0]
			if len(roots) > base && c.size > room {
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
		if rechecking {
			callers = nil
		}
		if len(roots) == base {
			continue
		}
		var hints []tsContextImport
		q.CollectReceivers = nil
		if !rechecking && q.Method == "textDocument/references" && !q.JavaScript {
			q.CollectReceivers = func() bool { return graph.limited }
		}
		q.ReferenceName = word
		q.ReserveImports = func(inspect tsbridge.ReceiverImports) {
			hints = v.tsBatchImports(graph, roots, word, inspect, q.Method == "textDocument/implementation", rechecking)
		}
		queryRoots := roots
		if keepActive {
			queryRoots = slices.Clone(roots)
			queryRoots[0], queryRoots[1] = queryRoots[1], queryRoots[0]
		}
		part, ok := tsbridge.Members(in.ctx, queryRoots, graph.config, graph.files, graph.read, q)
		if graph.unavailable || part.ReferenceTarget != target || part.KeepReceiver != initial.KeepReceiver {
			pending = nil
			continue
		}
		if ok {
			sites = append(sites, part.Sites...)
		}
		if len(part.MissingReceivers) > 0 {
			retries = v.tsMissingReceivers(retries, graph, part.MissingReceivers)
		}
		if graph.limited && len(hints) > 0 {
			last := ""
			for _, hint := range hints {
				if len(deferred) >= tsFileLimit/4 || in.ctx.Err() != nil {
					break
				}
				if _, loaded := graph.loaded[hint.dep]; loaded || hint.root == last || !graph.files.Contains(hint.dep) {
					continue
				}
				deferred = append(deferred, tsCaller{hint.root, len(graph.loaded[hint.root])})
				last = hint.root
			}
		}
		if pending != nil && !pending.remember(graph) {
			pending = nil
		}
	}
	if in.ctx.Err() != nil {
		return nil
	}
	if len(retries) > 0 && q.Method == "textDocument/references" && !q.JavaScript {
		extra, graph := v.tsRecheckReceivers(in, target, text, word, q, retries)
		if in.ctx.Err() != nil {
			return nil
		}
		sites = append(sites, extra...)
		if graph == nil || pending != nil && !pending.remember(graph) {
			pending = nil
		}
	}
	sites = mergeTSSites(sites)
	if pending != nil && pending.remember(in) && pending.save(sites, initial) && in.ctx.Err() == nil {
		v.manifest.storeTSReferences(pending)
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

type tsContextImport struct{ root, dep string }

// Scope each batch to the declarations that can describe a receiver.
// Common imports and modules beside the target break ties deterministically.
func (v *typeView) tsBatchImports(in *tsInput, roots []string, word string, inspect tsbridge.ReceiverImports, implementation, rechecking bool, priority ...string) (hints []tsContextImport) {
	dir := path.Dir(roots[0])
	hasHeritage := func(text string) bool {
		return strings.Contains(text, "extends") || implementation && strings.Contains(text, "implements")
	}
	scores := map[string]int{}
	var modules []string
	prioritize := func(name string, weight int) {
		if _, loaded := in.loaded[name]; loaded || name == "" {
			return
		}
		if scores[name] == 0 {
			modules = append(modules, name)
			if path.Dir(name) == dir {
				scores[name] = 2
			}
		}
		scores[name] += weight
	}
	for _, dep := range priority {
		prioritize(dep, len(roots)*4)
	}
	for i, root := range roots {
		if in.ctx.Err() != nil {
			return
		}
		text := in.loaded[root]
		caller := filepath.FromSlash(root)
		deps, _ := v.syntax.ECMAImportHints(caller, []byte(text))
		for _, dep := range deps {
			prioritize(filepath.ToSlash(dep), 1)
		}
		member := word
		if i == 0 {
			member = ""
		}
		if hasHeritage(text) || member != "" && strings.Contains(text, "."+member) {
			resolve := v.syntax.ECMAImportResolver(caller)
			direct, contextual := inspect(root, member)
			if !implementation && len(contextual) != 0 && sourceLanguage(caller) == "typescript" {
				for _, spec := range contextual {
					dep := filepath.ToSlash(resolve(spec))
					if dep == "" {
						continue
					}
					if rechecking {
						prioritize(dep, len(roots))
					} else {
						hints = append(hints, tsContextImport{root, dep})
					}
				}
			}
			for _, spec := range direct {
				prioritize(filepath.ToSlash(resolve(spec)), len(roots))
			}
		}
	}
	slices.SortFunc(modules, func(a, b string) int {
		return cmp.Or(cmp.Compare(scores[b], scores[a]), cmp.Compare(a, b))
	})
	// Reserve receiver classes and imported ancestors while there is still
	// space for shared, contextual and compiler-discovered dependencies.
	var inherited []string
	for _, name := range modules {
		if in.ctx.Err() != nil || in.limited || len(in.loaded) >= tsFileLimit*11/16 || scores[name] < len(roots) {
			break
		}
		if text, ok := in.read(name); ok && hasHeritage(text) {
			inherited = append(inherited, name)
		}
	}
	for i := 0; i < len(inherited); i++ {
		if in.ctx.Err() != nil || in.limited || len(in.loaded) >= tsFileLimit*3/4 {
			break
		}
		name := inherited[i]
		resolve := v.syntax.ECMAImportResolver(filepath.FromSlash(name))
		direct, _ := inspect(name, "")
		for _, spec := range direct {
			if in.ctx.Err() != nil || in.limited || len(in.loaded) >= tsFileLimit*3/4 {
				break
			}
			dep := filepath.ToSlash(resolve(spec))
			if _, loaded := in.loaded[dep]; !loaded && dep != "" {
				if text, ok := in.read(dep); ok && hasHeritage(text) {
					inherited = append(inherited, dep)
				}
			}
		}
	}
	for _, name := range modules {
		if in.ctx.Err() != nil || in.limited || len(in.loaded) >= tsFileLimit*7/8 {
			return
		}
		in.read(name)
	}
	return hints
}
