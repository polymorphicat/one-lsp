package lexical

import "github.com/polymorphicat/one-lsp/internal/protocol"

// Resolve only the receiver's import chain and bases. A partially typed
// attribute may be absent from every dependency, including the owning class.
type pyLookup struct {
	dynamic  bool
	imported func(*file, string) *file
	budget   int
	self     pyDecl
}

type pyDecl struct {
	file     *file
	span     protocol.Range
	skipOwn  bool
	instance bool
}

func (idx *Index) suggestPython(b *builder, u use, items *suggestions, load func(string)) {
	imported := idx.imported
	if load != nil {
		imported = idx.loadModule(load)
	}
	q := pyLookup{budget: pyQueryBudget}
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
	b.py.paths = b.pyPaths
	owner := q.receiver(b.file, path)
	if owner.file == nil {
		return
	}
	if owner.span == (protocol.Range{}) {
		q.moduleNames(owner.file, make(map[*file]bool), func(name string) { items.add(name, u.name, 1) })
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

func (q *pyLookup) receiver(f *file, path pyPath) pyDecl {
	owner := q.resolve(f, path.root)
	if owner.file == nil || owner.file.py == nil {
		return pyDecl{}
	}
	if alias, ok := owner.file.py.paths[owner.span]; ok {
		owner = q.receiver(owner.file, alias)
	} else if local, ok := owner.file.py.locals[owner.span]; ok {
		if local.self && q.self.file != nil {
			owner = q.self
		} else {
			owner = q.resolve(owner.file, local.owner)
		}
		if owner.file != nil && owner.file.py != nil {
			if ret, ok := owner.file.py.returns[owner.span]; ok {
				owner = q.resolve(owner.file, ret)
			}
			owner.instance = true
		}
	}
	for i := len(path.steps) - 1; i >= 0 && owner.file != nil; i-- {
		step := path.steps[i]
		if step == pyGuardStep || step == pyDynamicStep {
			if step == pyDynamicStep {
				if q.imported(f, "importlib") != nil {
					return pyDecl{}
				}
				q.dynamic = true
			}
			owner.instance = true
			continue
		}
		if step == pyCopyStep {
			if q.imported(f, "copy") != nil {
				return pyDecl{}
			}
			continue
		}
		if step == "()" {
			if ret, ok := owner.file.py.returns[owner.span]; ok {
				owner = q.resolve(owner.file, ret)
			}
			owner.instance = true
			continue
		}
		if owner.span == (protocol.Range{}) {
			owner = q.export(owner.file, step)
			continue
		}
		if step == "__class__" && owner.instance && i > 0 && path.steps[i-1] == "()" {
			i--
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
			if ret, ok := f.py.paths[m.span]; ok && m.kind != pyAttribute && m.typ == (binding{}) {
				old := q.self
				if !owner.skipOwn || old.file == nil {
					q.self = owner
					q.self.skipOwn = false
				}
				next = q.receiver(f, ret)
				q.self = old
			} else {
				next = q.resolve(f, m.typ)
				next.instance = true
			}
			return true
		})
		owner = next
	}
	return owner
}

// Prefer a declaration on the actual class to a shadowed base member. The
// visited set is local to one step, so a method may return its own type.
func (q *pyLookup) members(owner pyDecl, seen map[pyDecl]bool, visit func(*file, string, pyMember) bool) bool {
	if owner.file == nil || owner.file.py == nil || seen[owner] || q.budget <= 0 {
		return false
	}
	seen[owner] = true
	class := owner.file.py.classes[owner.span]
	for _, member := range class.members {
		if !owner.skipOwn && visit(owner.file, class.name, member) {
			return true
		}
	}
	if len(class.bases) > 1 {
		ancestors, valid := q.ancestors(owner, make(map[pyDecl]bool))
		if !valid {
			return false
		}
		for _, base := range ancestors {
			c := base.file.py.classes[base.span]
			for _, m := range c.members {
				if visit(base.file, c.name, m) {
					return true
				}
			}
		}
		return false
	}
	for _, base := range class.bases {
		if q.members(q.resolve(owner.file, base), seen, visit) {
			return true
		}
	}
	return false
}

func (q *pyLookup) moduleNames(f *file, seen map[*file]bool, add func(string)) {
	if f == nil || f.py == nil || seen[f] || q.budget <= 0 {
		return
	}
	seen[f] = true
	for name := range f.exports {
		add(name)
	}
	for _, spec := range f.py.stars {
		dep := q.imported(f, spec)
		lists := q.exportLists(dep, nil)
		q.moduleNames(dep, seen, func(name string) {
			if lists.public(name) {
				add(name)
			}
		})
	}
}
