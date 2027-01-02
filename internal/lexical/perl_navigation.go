package lexical

import (
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

// Only a concrete subroutine body supplies an implementation.
func (idx *Index) PerlImplementation(uri string, at protocol.Position) []protocol.Location {
	defs := idx.Definition(uri, at)
	if len(defs) != 1 {
		return nil
	}
	f := idx.files[protocol.FilePath(defs[0].URI)]
	if f == nil || f.lang != "perl" {
		return nil
	}
	body := func(items []symbol) bool {
		for _, item := range items {
			if item.kind == 12 && item.span == defs[0].Range {
				return true
			}
		}
		return false
	}
	if body(f.outline) {
		return defs
	}
	for _, group := range f.members {
		if body(group.items) {
			return defs
		}
	}
	return nil
}

func (idx *Index) suggestPerl(f *file, u use, items *suggestions) {
	if u.member == "" {
		for s := u.scope; s != nil; s = s.parent {
			for key, t := range s.names {
				name, ok := strings.CutPrefix(key, u.name)
				if ok && t.module == "" && protocol.Compare(t.span.Start, u.span.Start) <= 0 {
					items.add(name, "local", 6)
				}
			}
		}
		return
	}
	prefix := u.name + "."
	origins := map[string]string{}
	collect := func(names map[string]binding, origin string) {
		for key, t := range names {
			name, ok := strings.CutPrefix(key, prefix)
			if !ok {
				continue
			}
			if _, dup := origins[name]; dup || t.module != "" {
				origins[name] = ""
			} else {
				origins[name] = origin
			}
		}
	}
	s := u.scope
	for s.parent != nil {
		s = s.parent
	}
	collect(s.names, "local")
	// The import list also contains later require statements. Only a
	// module visible at this call site may contribute external members.
	for _, r := range f.refs {
		if r.target.module != u.name || r.target.name != u.name || protocol.Compare(r.span.End, u.span.Start) > 0 {
			continue
		}
		if dep := idx.imported(f, u.name); dep != nil {
			collect(dep.exports, dep.uri)
		}
		break
	}
	for name, origin := range origins {
		if origin != "" {
			items.add(name, origin, 3)
		}
	}
}
