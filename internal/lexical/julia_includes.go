package lexical

import (
	"path/filepath"
	"strconv"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

// Reverse only literal includes below the containing directory. This keeps
// the candidate set identical to what a cold session can discover by looking
// in ancestor directories. Explicit forward paths retain their usual rules.
func (f *file) juliaIncludes(yield func(string) bool) {
	for _, spec := range f.imports {
		local := filepath.FromSlash(spec)
		if filepath.IsLocal(local) && !yield(juliaEdge+filepath.Join(f.dir, local)) {
			return
		}
	}
}

func juliaUnbound(f *file, t binding) bool {
	if t.module != included || strings.Contains(t.name, ".") || f.exports[juliaUsing].name != "" {
		return false
	}
	_, known := f.exports[t.name]
	return !known
}

// A file can be evaluated by several modules. Its path alone then gives
// no unique enclosing scope, even when only one module has a matching name.
func (idx *Index) juliaParent(f *file) (*file, binding) {
	path := protocol.FilePath(f.uri)
	var parent *file
	var edge binding
	for _, candidate := range idx.qualified[juliaEdge+path] {
		for i, spec := range candidate.imports {
			if filepath.Join(candidate.dir, filepath.FromSlash(spec)) != path || idx.modulePath(candidate, spec, idx.knownModule) != path {
				continue
			}
			edge = candidate.exports[juliaEdge+strconv.Itoa(i)]
			module := strings.TrimSuffix(edge.name, ".")
			if parent != nil || module == "" || candidate.exports[juliaModule+module].module != juliaModule ||
				candidate.exports[module].module != "" {
				return nil, binding{}
			}
			parent = candidate
		}
	}
	return parent, edge
}

// JuliaUsesSibling selects potential callers without claiming a binding.
// The include graph is checked again at resolution time.
func (idx *Index) JuliaUsesSibling(path, name string) bool {
	f := idx.files[path]
	if f != nil && f.lang == "julia" {
		for _, r := range f.refs {
			if r.target.name == name && juliaUnbound(f, r.target) {
				return true
			}
		}
	}
	return false
}

// JuliaOwner returns an explicit module's source path for dependency loading.
func (idx *Index) JuliaOwner(path string) string {
	f := idx.files[path]
	if f != nil && f.lang == "julia" {
		if parent, _ := idx.juliaParent(f); parent != nil {
			return protocol.FilePath(parent.uri)
		}
	}
	return ""
}
