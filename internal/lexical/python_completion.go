package lexical

import "github.com/polymorphicat/one-lsp/internal/protocol"

// Resolve only the receiver's import chain and bases. A partially typed
// attribute may be absent from every dependency, including the owning class.
type pyCompletion struct {
	*Index
	active   *builder
	imported func(*file, string) *file
	budget   int
}

type pyDecl struct {
	file *file
	span protocol.Range
}

func (idx *Index) suggestPython(b *builder, u use, items *suggestions, load func(string)) {
	imported := idx.imported
	if load != nil {
		imported = idx.loadModule(load)
	}
	q := pyCompletion{Index: idx, active: b, budget: 96}
	// Count re-exports too. Several bases may lead back to the same package.
	q.imported = func(from *file, module string) *file {
		if q.budget <= 0 {
			return nil
		}
		q.budget--
		return imported(from, module)
	}
	path, ok := b.pyPaths[u.span]
	if !ok {
		path.root, ok = u.scope.lookup(u.name)
		if !ok {
			return
		}
	}
	owner := q.receiver(path)
	if owner.file == nil {
		return
	}
	if owner.span == (protocol.Range{}) {
		for name := range owner.file.exports {
			items.add(name, u.name, 1)
		}
		return
	}
	if sig := owner.file.py.signatures[owner.span]; sig.class != "" {
		for _, field := range sig.params {
			items.add(field.name, field.annotation, pyAttribute)
		}
	}
	q.members(owner, make(map[pyDecl]bool), func(f *file, class string, m pyMember) bool {
		items.add(m.name, class, m.kind)
		return false
	})
}

func (q *pyCompletion) resolve(f *file, t binding) pyDecl {
	if t == (binding{}) || q.budget <= 0 {
		return pyDecl{}
	}
	q.budget--
	if t.module == "" && t.name != "" {
		t = f.exports[t.name]
		if t == (binding{}) {
			return pyDecl{}
		}
	}
	decl := q.resolveWith(f, ref{target: t}, q.imported)
	if decl.URI == q.active.uri {
		f = q.active.file
	} else {
		f = q.files[protocol.FilePath(decl.URI)]
	}
	if f == nil || f.py == nil {
		return pyDecl{}
	}
	return pyDecl{f, decl.Range}
}

func (q *pyCompletion) receiver(path pyPath) pyDecl {
	owner := q.resolve(q.active.file, path.root)
	if owner.file == nil {
		return pyDecl{}
	}
	if alias, ok := q.active.pyPaths[owner.span]; ok && owner.file == q.active.file {
		owner = q.receiver(alias)
	} else if local, ok := owner.file.py.locals[owner.span]; ok {
		owner = q.resolve(owner.file, local.owner)
	}
	for i := len(path.steps) - 1; i >= 0 && owner.file != nil; i-- {
		step := path.steps[i]
		if step == "()" {
			if ret, ok := owner.file.py.returns[owner.span]; ok {
				owner = q.resolve(owner.file, ret)
			}
			continue
		}
		if owner.span == (protocol.Range{}) {
			owner = q.resolve(owner.file, owner.file.exports[step])
			continue
		}
		var next pyDecl
		q.members(owner, make(map[pyDecl]bool), func(f *file, class string, m pyMember) bool {
			if m.name != step {
				return false
			}
			if m.kind == pyMethod {
				if i == 0 || path.steps[i-1] != "()" {
					return true
				}
				i--
			}
			next = q.resolve(f, m.typ)
			return true
		})
		owner = next
	}
	return owner
}

// Prefer a declaration on the actual class to a shadowed base member. The
// visited set is local to one step, so a method may return its own type.
func (q *pyCompletion) members(owner pyDecl, seen map[pyDecl]bool, visit func(*file, string, pyMember) bool) bool {
	if owner.file == nil || seen[owner] || q.budget <= 0 {
		return false
	}
	seen[owner] = true
	class := owner.file.py.classes[owner.span]
	for _, member := range class.members {
		if visit(owner.file, class.name, member) {
			return true
		}
	}
	for _, base := range class.bases {
		if q.members(q.resolve(owner.file, base), seen, visit) {
			return true
		}
	}
	return false
}
