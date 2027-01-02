package server

import (
	"bytes"
	"slices"
	"unicode/utf8"

	"github.com/polymorphicat/one-lsp/internal/jvm"
	"github.com/polymorphicat/one-lsp/internal/lexical"
	"github.com/polymorphicat/one-lsp/internal/protocol"
)

// Keep at most one scan per session. The hints are a superset for pending
// files only. An edit to a loaded file never needs stale disk contents.
type callerSearch struct {
	path, name string
	ready      bool
	hints      map[string][]string
}

// Only JVM searches span every workspace root and carry no target path.
// Other language families may have the same spelling.
func (s *callerSearch) jvmName(name string) bool {
	return s != nil && s.path == "" && s.name == name
}

func (q *loadQuery) rememberSearch(search *callerSearch) {
	if q.cancelled() || q.failed != 0 || q.loaded == len(q.files) {
		return
	}
	// Paths in the lists already belong to the manifest. Bound the additional
	// map keys and slices, even for generated files with thousands of imports.
	budget := 4 << 20
	for key, paths := range search.hints {
		budget -= len(key) + 96 + cap(paths)*16
		if budget < 0 {
			return
		}
	}
	search.ready = true
	q.lastSearch = search
}

func (q *loadQuery) selectCallers(path string, at protocol.Position) bool {
	// A second read costs more than eagerly indexing a handful of small
	// files. Coverage queries always take the exhaustive route.
	if q.peek == nil || len(q.files) < 32 || !q.known(path) || q.loaded == len(q.files) {
		return false
	}
	if language(path) == "jvm" {
		return q.jvmReferences(path, at)
	}
	switch lexical.Family(path) {
	case "rust":
		return q.rustReferences(path, at)
	case "dart":
		return q.dartReferences(path, at)
	case "python":
		return q.pythonReferences(path, at)
	case "csharp", "php", "shellscript", "r", "ruby", "swift", "perl", "elixir", "haskell", "julia", "clojure":
		return q.namedReferences(path, at)
	case "native", "cmake":
		return q.nativeReferences(path, at)
	case "ecma":
		q.ecmaReferences(path, at)
		return true
	}
	return false
}

func (q *loadQuery) ecmaReferences(path string, at protocol.Position) {
	q.load(path)
	def := q.syntax.FollowImport(path, at, q.load)
	target := filePath(def.URI)
	if target == "" {
		return
	}
	search := q.lastSearch
	related := q.syntax.RelatedFiles(path)
	if search == nil || search.path == "" || !related(search.path) {
		search = &callerSearch{path: target, hints: make(map[string][]string)}
		q.loadFiles(q.scanECMAHints(related, search.hints))
	} else if search.ready && search.path == target {
		return
	}

	// An interrupted search must not reuse an earlier ready flag for
	// a different target in the same workspace.
	q.lastSearch = nil

	// A previously cold file may now contain an unsaved re-export. Merge
	// its actual edges without mutating the stored map or any shared scan.
	live := make(map[string][]string)
	for caller := range q.files {
		if q.cancelled() {
			return
		}
		if q.pending(caller) || !related(caller) {
			continue
		}
		for _, dep := range q.syntax.ECMAReexports(caller) {
			live[dep] = append(live[dep], caller)
		}
	}
	checked := 0
	q.walk(target, func(from string) []string {
		var next []string
		callers := append(live[from], lexical.ECMACallers(search.hints, from)...)
		slices.Sort(callers)
		for _, caller := range slices.Compact(callers) {
			if checked > 0 && checked%scriptCallerBatch == 0 && q.betweenBatches != nil {
				q.betweenBatches()
			}
			checked++
			if q.cancelled() {
				break
			}
			if q.pending(caller) && !q.mayImportECMA(caller, from) {
				continue
			}
			q.load(caller)
			if slices.Contains(q.syntax.ECMAReexports(caller), from) {
				q.syntax.LoadECMAStars(caller, q.load)
				next = append(next, caller)
			}
		}
		return next
	})
	search.path = target
	q.rememberSearch(search)
}

// Recheck basename collisions through the same revision-bound reader.
// Read errors and malformed input must reach the normal loader.
func (q *loadQuery) mayImportECMA(caller, from string) bool {
	data, err := q.peek(caller)
	if err != nil {
		return true
	}
	deps, ok := q.syntax.ECMAImportHints(caller, data)
	return !ok || slices.Contains(deps, from)
}

// Inspect only pending files. Already parsed files can be newer than disk.
// Defer all loads (including read failures) until after this pass, so the
// manifest stays stable and progress reports a single scan phase.
func (q *loadQuery) visitCandidates(accept func(string) bool, visit func(string)) {
	q.started = true
	done := 0
	for path := range q.files {
		if q.cancelled() {
			return
		}
		if done%64 == 0 {
			q.work.report("loading", done, len(q.files))
			q.progress("loading", done, len(q.files))
		}
		done++
		if q.pending(path) && accept(path) {
			visit(path)
		}
	}
}

func (q *loadQuery) scanCandidates(accept func(string) bool, match func(string, []byte) bool) []string {
	var candidates []string
	q.visitCandidates(accept, func(path string) {
		data, err := q.peek(path)
		if err != nil || match(path, data) {
			candidates = append(candidates, path)
		}
	})
	if q.cancelled() {
		return nil
	}
	return candidates
}

// Use the spelling filter only for eligible JVM types and callables. A
// positive hit still goes through the regular parser and symbol resolver.
func (q *loadQuery) jvmReferences(path string, at protocol.Position) bool {
	if !q.directJVM(path, at) {
		q.dependencies(path, at)
	}
	uri := fileURI(path)
	name := q.jvm.ReferenceName(uri, at)
	if name == "" {
		return false
	}
	search := q.lastSearch
	if !search.jvmName(name) || (!search.ready && search.hints == nil) {
		search = &callerSearch{name: name, hints: make(map[string][]string)}
		candidates := q.scanCandidates(func(p string) bool { return language(p) == "jvm" }, func(path string, data []byte) bool {
			if bytes.Contains(data, []byte(name)) {
				return true
			}
			hints, ok := jvm.DeclarationHints(path, data)
			// A file with many overloads is still a single supplier.
			slices.Sort(hints)
			for _, hint := range slices.Compact(hints) {
				search.hints[hint] = append(search.hints[hint], path)
			}
			return !ok
		})
		q.loadFiles(candidates)
	} else if search.ready {
		return true
	}
	// A factory or superclass that supplies a receiver type need not
	// mention the searched method. Follow the resolver's missing inputs.
	for !q.cancelled() {
		before := q.loaded
		var extra []string
		for owner := range q.jvm.ReferenceOwners(uri, at) {
			for _, p := range search.hints[owner] {
				if q.files[p] == "" {
					extra = append(extra, p)
				}
			}
		}
		if len(extra) == 0 {
			break
		}
		q.loadFiles(extra)
		if before == q.loaded {
			return false
		}
	}
	if q.jvm.ReferenceName(uri, at) != name {
		return false
	}
	q.rememberSearch(search)
	// Even when supplier hints exceed the session budget, an unchanged
	// manifest can reuse the completed scan. Any edit clears ready and
	// forces a fresh scan when hints were discarded.
	if !q.cancelled() && q.failed == 0 && q.loaded < len(q.files) && q.lastSearch != search {
		q.lastSearch = &callerSearch{name: name, ready: true}
	}
	return true
}

// A top-level function can be in any Kotlin file, including files outside
// the conventional package directory. Check the spelling first, then let
// the index verify a unique package-level declaration. Common spellings
// would expand too many unrelated files, so keep the usual package walk.
func (q *loadQuery) directKotlin(uri string, at protocol.Position) bool {
	if q.peek == nil || len(q.files) < 32 || q.loaded == len(q.files) {
		return false
	}
	path, name := q.jvm.KotlinCall(uri, at)
	if name == "" {
		return false
	}
	if !q.lastSearch.jvmName(name) {
		needle := []byte(name)
		files := q.scanCandidates(func(p string) bool {
			return sourceLanguage(p) == "kotlin"
		}, func(_ string, data []byte) bool {
			return bytes.Contains(data, needle)
		})
		if len(files) > 32 || q.cancelled() {
			return false
		}
		q.loadFiles(files)
	}
	if q.failed != 0 || q.cancelled() || !q.jvm.KotlinCallHit(uri, at, path) {
		return false
	}
	// Only Kotlin spellings were checked. A reverse lookup still needs
	// supplier hints and callers from every JVM language.
	if !q.lastSearch.jvmName(name) {
		q.lastSearch = &callerSearch{name: name}
	}
	return true
}

// A negative Scala lookup normally parses the whole JVM workspace. Rule it
// out only when no source can supply the necessary name. Never peek at disk
// for an overlay: scanCandidates skips loaded files and MissingScalaName
// checks the live bindings. Other JVM languages can synthesize names.
func (q *loadQuery) absentScalaName(uri string, at protocol.Position) bool {
	if q.peek == nil || len(q.files) < 32 || q.loaded == len(q.files) || q.failed != 0 {
		return false
	}
	name := q.jvm.MissingScalaName(uri, at)
	if name == "" {
		return false
	}
	possible := false
	escaped := q.scanCandidates(func(path string) bool {
		if possible || language(path) != "jvm" {
			return false
		}
		possible = sourceLanguage(path) != "scala"
		return !possible
	}, func(_ string, data []byte) bool {
		possible = bytes.Contains(data, []byte(name))
		return bytes.Contains(data, []byte(`\u`)) || !utf8.Valid(data)
	})
	if possible || q.cancelled() || len(escaped) > 128 {
		return false
	}
	// Read failures, possible Unicode escapes and unusual encodings must
	// go through normal parsing before a miss is reliable.
	q.loadFiles(escaped)
	return !q.cancelled() && q.failed == 0 && q.jvm.MissingScalaName(uri, at) == name
}
