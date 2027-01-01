package lexical

import (
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

// RustReferenceNames lists source spellings of a declaration in the currently
// loaded modules. A file using a local alias must contain the original name in
// its use statement. A public alias introduces a new spelling in other files,
// so the caller repeats selection after loading the matching modules.
func (idx *Index) RustReferenceNames(def protocol.Location, load func(string)) map[string]bool {
	names := map[string]bool{}
	var owners []string
	related := idx.RelatedFiles(protocol.FilePath(def.URI))
	for path, f := range idx.files {
		if len(f.exports) == 0 || !related(path) {
			continue
		}
		exports := false
		for key, target := range f.exports {
			if strings.HasPrefix(key, rustModKey) {
				continue
			}
			if target.module == "" {
				if f.uri != def.URI || target.span != def.Range {
					continue
				}
			} else if idx.resolve(f, ref{target: target}) != def {
				continue
			}
			// Macro namespace markers and generated impl keys are internal.
			// A generated method is spelled by its final path segment.
			name := strings.TrimPrefix(key, macroKey)
			if i := strings.LastIndex(name, "::"); i >= 0 {
				name = name[i+2:]
			}
			names[name] = true
			exports = true
		}
		if exports && load != nil {
			owners = append(owners, path)
		}
	}
	// A caller may spell crate::api::item::paint while neither parent
	// mentions paint. Load the declaring modules after iterating the index.
	known := func(path string) bool { return idx.knownModule(path) && related(path) }
	for _, path := range owners {
		for depth := 0; depth < 64; depth++ {
			parent := rustModuleParent(path, known)
			if parent == "" || parent == path {
				break
			}
			if idx.files[parent] == nil {
				load(parent)
			}
			path = parent
		}
	}
	return names
}

// RustFreeFunction identifies unambiguous module-level declarations and
// qualified imports. These already have lexical binding checks, so preparing
// a rename need not initialize rust-src or the semantic crate graph.
func (idx *Index) RustFreeFunction(uri string, at protocol.Position) bool {
	f := idx.files[protocol.FilePath(uri)]
	r, ok := f.refAt(at)
	if !ok || r.target.module == "" && r.span != r.target.span {
		return false
	}
	def := idx.resolve(f, r)
	target := idx.files[protocol.FilePath(def.URI)]
	if target == nil || target.partial {
		return false
	}
	for _, symbol := range target.outline {
		if symbol.span == def.Range && symbol.kind == 12 && !strings.Contains(symbol.name, "::") {
			return target.exports[symbol.name].span == def.Range
		}
	}
	return false
}

// RustMacroBinding recognizes only explicit macro exports, including a
// generated method whose exact location is a literal token in the macro.
// The semantic graph may provide the source of the generator instead.
func (idx *Index) RustMacroBinding(uri string, at protocol.Position) bool {
	f := idx.files[protocol.FilePath(uri)]
	r, ok := f.refAt(at)
	if !ok {
		return false
	}
	if r.target.module != "" {
		return strings.HasPrefix(r.target.name, macroKey)
	}
	for name, binding := range f.exports {
		if strings.HasPrefix(name, macroKey) && binding.module == "" && binding.span == r.target.span {
			return true
		}
	}
	return false
}
