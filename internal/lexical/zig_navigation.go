package lexical

import "github.com/polymorphicat/one-lsp/internal/protocol"

// Type navigation follows local aliases through imports. F12 still lands
// on the alias. Only functions with a body can be implementation targets.
func (idx *Index) ZigNavigation(uri string, at protocol.Position, implementation bool, load func(string)) []protocol.Location {
	f := idx.files[protocol.FilePath(uri)]
	hit, ok := f.refAt(at)
	if !ok || f.zig == nil {
		return nil
	}
	path := f.zig.bindingPath(hit.target)
	if path == "" {
		return nil
	}
	lookup := zigResolver{imported: idx.imported}
	if load != nil {
		lookup.imported = idx.loadModule(load)
	}
	v := lookup.unwrap(lookup.eval(f, path, nil))
	if v.decl == nil || v.depth != 0 || v.tuple {
		return nil
	}
	if implementation {
		if v.decl.sig == nil || !v.decl.sig.body || v.instance {
			return nil
		}
	} else if v.decl.kind != 23 && v.decl.kind != 10 {
		return nil
	}
	return []protocol.Location{v.location()}
}

func (z *zigFile) bindingPath(t binding) string {
	switch t.module {
	case zigMember:
		return t.name
	case "":
		for _, local := range z.locals {
			if local.at == t.span.Start {
				return local.path
			}
		}
		for name, decl := range z.decls {
			if decl.kind != 0 && decl.span == t.span {
				return name
			}
		}
	}
	return ""
}
