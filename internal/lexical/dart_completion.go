package lexical

import (
	"strings"
)

func (idx *Index) suggestDart(b *builder, u use, items *suggestions, load func(string)) {
	imported := idx.imported
	if load != nil {
		imported = idx.loadModule(load)
	}
	q := newDartLookup(cacheDartModules(imported))
	f := b.file
	dot := strings.LastIndexByte(u.member, '.')
	if dot < 0 {
		for s := u.scope; s != nil; s = s.parent {
			for name, target := range s.names {
				decl := f.dart.decls[target.span]
				items.add(name, decl.label, dartCompletionKind(decl))
			}
		}
		q.suggestImports(f, "", items)
		return
	}
	path := u.member[:dot]
	receiver := q.resolve(f, dartBind(u.scope, path))
	if receiver.file == nil {
		return
	}
	if receiver.decl().kind == dartNamespace {
		q.suggestImports(f, path, items)
		return
	}
	static := receiver.decl().kind == dartClass && !strings.HasSuffix(path, "()") && path != "this" && path != "super"
	for owner := q.class(receiver); owner.file != nil && q.steps > 0; owner = q.parent(owner) {
		prefix := owner.decl().key + "."
		for key, export := range owner.file.exports {
			name, ok := strings.CutPrefix(key, prefix)
			if !ok || export.module != "" || (owner.file.uri != f.uri && strings.HasPrefix(name, "_")) {
				continue
			}
			decl := owner.file.dart.decls[export.span]
			if decl.kind == dartConstructor {
				name = strings.TrimPrefix(name, "new.")
			}
			if decl.static == static {
				items.add(name, decl.label, dartCompletionKind(decl))
			}
		}
		if static {
			return
		}
	}
}

func (q *dartLookup) suggestImports(f *file, prefix string, items *suggestions) {
	// Gather candidate spellings once, then apply the normal visibility
	// resolver so hidden or ambiguous names cannot leak through completions.
	seen := map[*file]bool{}
	names := map[string]bool{}
	var visit func(*file, bool)
	visit = func(src *file, export bool) {
		if src == nil || src.dart == nil || seen[src] || len(seen) >= 128 {
			return
		}
		seen[src] = true
		if export {
			for name := range src.exports {
				if strings.HasPrefix(name, items.prefix) && !strings.Contains(name, ".") && !strings.HasPrefix(name, "_") {
					names[name] = true
				}
			}
		}
		for _, e := range src.dart.edges {
			if e.export == export && (export || e.prefix == prefix) {
				visit(q.imported(src, e.spec), true)
			}
		}
	}
	visit(f, false)
	for name := range names {
		owner := newDartLookup(q.imported).visible(f, prefix, name)
		if owner.file != nil {
			decl := owner.decl()
			items.add(name, decl.label, dartCompletionKind(decl))
		}
	}
}

func dartCompletionKind(decl dartDecl) int {
	switch decl.kind {
	case dartClass:
		return 7
	case dartFunction:
		return 3
	case dartMethod:
		return 2
	case dartField:
		return 5
	case dartConstructor:
		return 4
	case dartNamespace:
		return 9
	case dartEnumMember:
		return 20
	}
	return 6
}
