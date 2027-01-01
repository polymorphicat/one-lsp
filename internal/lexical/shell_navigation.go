package lexical

import "github.com/polymorphicat/one-lsp/internal/protocol"

// A later unconditional source can replace a function. Walk visible
// directives backwards, including re-sourcing the same file. A computed
// import, unset or cycle is a barrier, not permission to use an older body.
func (idx *Index) sourcedFunction(start *file, name string, at protocol.Position) protocol.Location {
	active := make(map[*file]bool)
	budget := 256
	var visit func(*file) (protocol.Location, bool)
	visit = func(f *file) (protocol.Location, bool) {
		if active[f] || budget == 0 {
			return protocol.Location{}, true
		}
		budget--
		active[f] = true
		defer delete(active, f)

		direct := f == start
		local, defined := f.exports[name]
		if direct && defined && protocol.Compare(local.span.Start, at) > 0 {
			defined = false
			local = binding{}
		}
		paths := f.shellSourcesAfter(at, direct, local.span.Start)
		for i := len(paths) - 1; i >= 0; i-- {
			if paths[i] == shellUnknownSource {
				return protocol.Location{}, true
			}
			if dep := idx.imported(f, paths[i]); dep != nil {
				if site, decided := visit(dep); decided {
					return site, true
				}
			}
		}
		if !defined || local.module != "" {
			return protocol.Location{}, defined
		}
		return protocol.Location{URI: f.uri, Range: local.span}, true
	}
	found, _ := visit(start)
	return found
}

// A statically bound shell function is its own implementation. Require
// a function declaration in the resolved file, even if a sourced variable
// has the same name. Never search PATH or execute a script.
func (idx *Index) ShellImplementation(uri string, at protocol.Position) []protocol.Location {
	defs := idx.Definition(uri, at)
	if len(defs) != 1 {
		return nil
	}
	f := idx.files[protocol.FilePath(defs[0].URI)]
	if f == nil || f.lang != "shellscript" {
		return nil
	}
	for _, sym := range f.outline {
		if sym.kind == 12 && sym.span == defs[0].Range {
			return defs
		}
	}
	return nil
}
