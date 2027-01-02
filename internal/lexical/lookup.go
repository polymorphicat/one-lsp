package lexical

import (
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

// NoReferenceAt reports a miss in an indexed file. Definition starts with
// the same lookup. Loading more modules can resolve a recorded reference,
// but cannot add a reference at this position in the current file.
func (idx *Index) NoReferenceAt(path string, at protocol.Position) bool {
	f := idx.files[path]
	_, found := f.refAt(at)
	return f != nil && !found
}

// LookupName is a necessary spelling, never evidence of a binding. A namespace
// alias still contains the original name at the using/use clause. For Python,
// callers must also follow the aliases exported by relative imports.
func (idx *Index) LookupName(path string, at protocol.Position) string {
	f := idx.files[path]
	r, ok := f.refAt(at)
	if !ok {
		return ""
	}
	switch r.target.module {
	case qualified, included:
		if f.lang == "lua" {
			if receiver, _, ok := luaInstalledPath(r.target.name); ok {
				return lookupName(f.lang, strings.TrimSuffix(receiver, "()"))
			}
		}
		return lookupName(f.lang, r.target.name)
	case "":
		if f.dart != nil {
			return f.dart.spelling(r.target.span)
		}
		for name, t := range f.exports {
			if t == r.target {
				return lookupName(f.lang, name)
			}
		}
		if f.py != nil {
			return f.py.fieldName(r.target.span)
		}
	}
	return ""
}

func lookupName(lang, name string) string {
	switch lang {
	case "csharp":
		leaf, _, _ := strings.Cut(name[strings.LastIndexByte(name, '.')+1:], "`")
		return leaf
	case "ruby":
		return name[strings.LastIndexAny(name, ".\x00")+1:]
	case "php", "c", "lua", "swift", "perl", "haskell", "julia":
		return name[strings.LastIndexByte(name, '.')+1:]
	case "clojure":
		return name[strings.LastIndexByte(name, '/')+1:]
	case "elixir":
		return elixirLookupName(name)
	case "sql":
		return "" // SQL keys can fold case and contain schema qualifiers.
	case "r":
		return strings.TrimPrefix(name, rCallPrefix)
	case "shellscript":
		return strings.TrimPrefix(name, "$")
	}
	return name
}

// SetManifest gives module lookup the complete file set of this session.
// A path chosen by resolution must not depend on which files were opened first.
func (idx *Index) SetManifest(known func(string) bool) {
	idx.manifestKnown = known
}

func (idx *Index) knownModule(path string) bool {
	if idx.manifestKnown != nil {
		return idx.manifestKnown(path)
	}
	return idx.files[path] != nil
}

// FollowImport loads a single binding and its re-export chain. Inline
// module lookup uses the same selection rules as the ordinary resolver.
func (idx *Index) FollowImport(path string, at protocol.Position, load func(string)) protocol.Location {
	f := idx.files[path]
	r, ok := f.refAt(at)
	if !ok {
		return protocol.Location{}
	}
	imported := idx.loadModule(load)
	if f.py != nil && r.target.module == "" {
		if local, ok := f.py.locals[r.target.span]; ok {
			idx.resolveWith(f, ref{target: local.owner}, imported)
		}
	}
	loc := idx.resolveWith(f, r, imported)
	if f.lua != nil {
		idx.luaAlternative(f, r.target, loc, imported)
	}
	return loc
}

func (idx *Index) loadModule(load func(string)) func(*file, string) *file {
	return func(from *file, spec string) *file {
		dep := idx.modulePathWithLoader(from, spec, idx.knownModule, load)
		if dep == "" {
			return nil
		}
		load(dep)
		return idx.files[dep]
	}
}

// PythonCallers follows only bindings that can name the requested declaration.
// Include re-exports even if the exporting module never invokes the function.
func (idx *Index) PythonCallers(path, name string, load func(string)) []string {
	f := idx.files[path]
	if f == nil {
		return nil
	}
	imported := idx.loadModule(load)
	var aliases []string
	for alias, t := range f.exports {
		if t.module != "" && t.name == name && alias != name {
			aliases = append(aliases, alias)
		}
	}
	if f.py != nil && !f.py.mayUse(name) {
		return aliases
	}
	seen := make(map[binding]bool)
	for _, r := range f.refs {
		t := r.target
		if t.name == name && t.module != "" && !seen[t] {
			seen[t] = true
			idx.resolveWith(f, r, imported)
		}
	}
	return aliases
}

// UsesInclude selects roots of literal include/source chains. Intermediate
// files need not mention the queried symbol at all.
func (idx *Index) UsesInclude(path, name string) bool {
	f := idx.files[path]
	if f == nil || len(f.imports) == 0 {
		return false
	}
	if f.lang == "lua" && f.luaInstalls(name) {
		return true
	}
	for _, r := range f.refs {
		if f.lang == "lua" && r.target.module == qualified && strings.HasPrefix(r.target.name, luaInitialized) && lookupName(f.lang, r.target.name) == name {
			return true
		}
		if r.target.module == included && lookupName(f.lang, r.target.name) == name {
			return true
		}
	}
	return false
}
