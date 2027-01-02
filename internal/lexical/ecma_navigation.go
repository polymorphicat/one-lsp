package lexical

import (
	"bytes"
	"context"
	"path/filepath"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

// ECMANavigation returns a request-local view for live definition and
// reference lookups. Only an explicit relative module resolved against the
// session manifest can link two workspace folders. Keep edit, diagnostic
// and snapshot resolution on the original, root-local index.
func (idx *Index) ECMANavigation() *Index {
	if len(idx.roots) < 2 {
		return idx
	}
	view := *idx
	view.scriptRoots = true
	return &view
}

// ECMAImportResolver resolves relative dependency hints against the same
// workspace manifest and root as the navigation index.
func (idx *Index) ECMAImportResolver(path string) func(string) string {
	dir, lang := filepath.Dir(path), Language(path)
	root := idx.root(dir)
	known := func(p string) bool {
		return idx.knownModule(p) && idx.relatedRoot(root, filepath.Dir(p), true)
	}
	return func(spec string) string {
		if !strings.HasPrefix(spec, "./") && !strings.HasPrefix(spec, "../") {
			return ""
		}
		return ecmaPath(filepath.Join(dir, filepath.FromSlash(spec)), lang, known)
	}
}

// ECMAImportHints returns a superset of the literal relative modules recognized
// by the parser. Strings in comments can cause extra work, never a binding.
// Fall back to the parser for unusual or unfinished strings.
func (idx *Index) ECMAImportHints(path string, src []byte) ([]string, bool) {
	resolve := idx.ECMAImportResolver(path)
	var paths []string
	ok := eachECMASpec(src, func(spec []byte) {
		if dep := resolve(string(spec)); dep != "" {
			paths = append(paths, dep)
		}
	})
	if !ok {
		return nil, false
	}
	return paths, true
}

// Record only the first component of the module basename. Resolving every
// import in the workspace is expensive. This key deliberately collides for
// TS / JS substitutions, declaration files, and dotted basenames. The full
// manifest and root checks run on hits only.
func AddECMAHints(hints map[string][]string, caller string, src []byte) bool {
	return eachECMASpec(src, func(spec []byte) {
		leaf := spec[bytes.LastIndexByte(spec, '/')+1:]
		if len(leaf) == 0 || bytes.Equal(leaf, []byte(".")) || bytes.Equal(leaf, []byte("..")) {
			leaf = []byte(filepath.Base(filepath.Join(filepath.Dir(caller), filepath.FromSlash(string(spec)))))
		}
		key, _, _ := bytes.Cut(leaf, []byte("."))
		list := hints[string(key)]
		if len(list) == 0 || list[len(list)-1] != caller {
			hints[string(key)] = append(list, caller)
		}
	})
}

// A directory import can also select its index file.
func ecmaCallerGroups(hints map[string][]string, target string) (direct, directory []string) {
	key, _, _ := strings.Cut(filepath.Base(target), ".")
	if key == "index" {
		dir, _, _ := strings.Cut(filepath.Base(filepath.Dir(target)), ".")
		directory = hints[dir]
	}
	return hints[key], directory
}

// ECMACallerCount estimates scan cost without copying the candidate lists.
func ECMACallerCount(hints map[string][]string, target string) int {
	direct, directory := ecmaCallerGroups(hints, target)
	return len(direct) + len(directory)
}

// Never mutate the stored slices when combining lists or sorting candidates.
func ECMACallers(hints map[string][]string, target string) []string {
	direct, directory := ecmaCallerGroups(hints, target)
	return append(append([]string(nil), direct...), directory...)
}

func eachECMASpec(src []byte, emit func([]byte)) bool {
	count := 0
	for len(src) > 0 {
		i := bytes.Index(src, []byte("./"))
		if i < 0 {
			break
		}
		start := i
		if start > 0 && src[start-1] == '.' {
			start--
		}
		if start > 0 && (src[start-1] == '\'' || src[start-1] == '"') {
			tail := src[start:]
			if len(tail) > 4096 {
				tail = tail[:4096]
			}
			end := bytes.IndexByte(tail, src[start-1])
			if end < 0 || count >= 4096 || bytes.ContainsAny(tail[:end], "\r\n\\") {
				return false
			}
			emit(tail[:end])
			count++
		}
		src = src[i+2:]
	}
	return true
}

// ECMAReexports follows only bindings forwarded by an export clause or by
// module.exports. Ordinary imports in loaded files are already indexed.
func (idx *Index) ECMAReexports(path string) []string {
	f := idx.files[path]
	if f == nil {
		return nil
	}
	var deps []string
	for _, spec := range f.ecmaStars() {
		if dep := idx.modulePath(f, spec, idx.knownModule); dep != "" {
			deps = append(deps, dep)
		}
	}
	for _, b := range f.exports {
		if b.module == "" {
			continue
		}
		if dep := idx.modulePath(f, b.module, idx.knownModule); dep != "" {
			deps = append(deps, dep)
		}
	}
	return deps
}

// A lexical import can only reach a declaration by its exported spelling,
// or by an alias on a forwarding edge. Wildcards preserve the name. Admit
// every renamed export, even from unrelated modules, and resolve matches
// normally so shadowing, ambiguous barrels and cycles keep their semantics.
func (idx *Index) ecmaSpellings(ctx context.Context, dst *file, span protocol.Range) map[string]bool {
	if span == (protocol.Range{}) {
		return nil // The target is a module, not a named declaration.
	}
	names := make(map[string]bool)
	for name, b := range dst.exports {
		if b.module == "" && b.span == span {
			names[name] = true
		}
	}
	if len(names) == 0 {
		return names
	}
	for _, f := range idx.files {
		if ctx.Err() != nil {
			return nil
		}
		if f.lang != "typescript" && f.lang != "javascript" {
			continue
		}
		for name, b := range f.exports {
			if b.module != "" && name != b.name {
				names[name] = true
				if len(names) > ecmaExportLimit {
					return nil
				}
			}
		}
	}
	if names["default"] || names[commonDefault] {
		names["default"], names[jsDefaultImport] = true, true
	}
	return names
}

// A reverse walk reaches a barrel through just one export. Its other wildcard
// sources can supply the same name, so check them before accepting a caller.
func (idx *Index) LoadECMAStars(path string, load func(string)) {
	f := idx.files[path]
	if f == nil || len(f.ecmaStars()) == 0 {
		return
	}
	imported := idx.loadModule(load)
	seen := map[*file]bool{}
	remaining := ecmaExportLimit
	var visit func(*file)
	visit = func(f *file) {
		if f == nil || seen[f] {
			return
		}
		seen[f] = true
		for _, spec := range f.ecmaStars() {
			if remaining == 0 {
				return
			}
			remaining--
			visit(imported(f, spec))
		}
	}
	visit(f)
}

const ecmaExportLimit = 512

type ecmaExport struct {
	file *file
	name string
}

type ecmaLookup struct {
	imported func(*file, string) *file
	seen     map[ecmaExport]bool
	edges    int
	conflict bool
}

// A named binding takes precedence over export *. Subgraphs can converge on
// the same declaration or include cycles. Neither implies a second binding.
func (q *ecmaLookup) resolve(f *file, t binding) protocol.Location {
	for t.module != "" {
		q.edges++
		if q.edges > ecmaExportLimit || t.module == ambiguous {
			q.conflict = true
			return protocol.Location{}
		}
		dep := q.imported(f, t.module)
		if dep == nil {
			// An unread wildcard source might contain a competing export.
			q.conflict = q.seen != nil
			return protocol.Location{}
		}
		if t.name == "" || t.name == "*" {
			return protocol.Location{URI: dep.uri}
		}
		// Error recovery can lose CommonJS export replacement and shadowing.
		if f.lang == "javascript" && f.partial || dep.lang == "javascript" && dep.partial || q.seen != nil && dep.partial {
			q.conflict = q.seen != nil
			return protocol.Location{}
		}
		name := t.name
		if name == jsDefaultImport || name == "default" && f.lang == "typescript" {
			name = "default"
			if _, ok := dep.exports[name]; !ok && dep.lang == "javascript" {
				name = commonDefault
			}
		}
		var found bool
		t, found = dep.exports[name]
		if !found {
			return q.wildcard(dep, name)
		}
		f = dep
	}
	return protocol.Location{URI: f.uri, Range: t.span}
}

func (q *ecmaLookup) wildcard(f *file, name string) protocol.Location {
	var match protocol.Location
	if name == "default" || name == commonDefault || len(f.ecmaStars()) == 0 {
		return match
	}
	if q.seen == nil {
		q.seen = make(map[ecmaExport]bool)
	}
	key := ecmaExport{f, name}
	if q.seen[key] {
		return match
	}
	q.seen[key] = true
	for _, spec := range f.ecmaStars() {
		site := q.resolve(f, binding{module: spec, name: name})
		if q.conflict || site.URI != "" && match.URI != "" && site != match {
			q.conflict = true
			return protocol.Location{}
		}
		if site.URI != "" {
			match = site
		}
	}
	return match
}

// ConflictingECMAImport distinguishes an unsafe wildcard lookup from a name
// the lexical index does not model and the compiler may still resolve.
func (idx *Index) ConflictingECMAImport(uri string, at protocol.Position) bool {
	f := idx.files[protocol.FilePath(uri)]
	r, ok := f.refAt(at)
	if !ok || r.target.module == "" {
		return false
	}
	q := ecmaLookup{imported: idx.imported}
	q.resolve(f, r.target)
	return q.conflict
}

// ECMAImportAt returns the literal relative module for this exact binding.
// Import hints, partial parses and unresolved local names are insufficient.
func (idx *Index) ECMAImportAt(path string, at protocol.Position) string {
	f := idx.files[path]
	r, ok := f.refAt(at)
	if !ok || f.partial || (f.lang != "javascript" && f.lang != "typescript") {
		return ""
	}
	spec := r.target.module
	if strings.HasPrefix(spec, "./") || strings.HasPrefix(spec, "../") {
		return spec
	}
	return ""
}
