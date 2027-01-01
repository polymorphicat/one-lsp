package lexical

import (
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

// Resolve only the receiver's import chain and bases. A partially typed
// attribute may be absent from every dependency, including the owning class.
type pyLookup struct {
	destinations []protocol.Location // public-name navigation only
	dynamic      bool
	imported     func(*file, string) *file
	budget       int
	self         pyDecl
}

type pyDecl struct {
	file     *file
	span     protocol.Range
	skipOwn  bool
	after    protocol.Range // local MRO anchor for super(Base, obj)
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
		path.root, ok = b.pyVisible(u, path.root, ok)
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

// An exported module variable can itself be an instance or another alias.
// Unwrap it just as we do a bare receiver imported with a from-statement.
func (q *pyLookup) value(owner pyDecl) pyDecl {
	if owner.file == nil || owner.file.py == nil {
		return pyDecl{}
	}
	if choices := owner.file.py.choices[owner.span]; len(choices) != 0 {
		return q.common(owner.file, choices, "")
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
	return owner
}

func (q *pyLookup) receiver(f *file, path pyPath) pyDecl {
	owner := q.value(q.resolve(f, path.root))
	for i := len(path.steps) - 1; i >= 0 && owner.file != nil; i-- {
		step := path.steps[i]
		if class, ok := strings.CutPrefix(step, pySuperStep); ok {
			// super(Base, obj) keeps obj's MRO. Looking up Base's own
			// parent would skip a sibling in a multiple-inheritance chain.
			anchor, known := f.exports[class]
			if !owner.instance || owner.file != f || !known || anchor.module != "" || anchor.span == (protocol.Range{}) {
				return pyDecl{}
			}
			owner.skipOwn = true
			if owner.span != anchor.span {
				owner.after = anchor.span
			}
			continue
		}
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
			owner = q.value(q.export(owner.file, step))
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
			if m.typ.module == pythonFieldAlias {
				if alias, ok := f.py.paths[m.typ.span]; ok {
					next = q.receiver(f, alias)
				}
				return true
			}
			ret, inferred := f.py.paths[m.span]
			choices := f.py.choices[m.span]
			if (inferred || len(choices) > 0) && m.kind != pyAttribute && m.typ == (binding{}) {
				old := q.self
				if !owner.skipOwn || old.file == nil {
					q.self = owner
					q.self.skipOwn, q.self.after = false, protocol.Range{}
				}
				if len(choices) > 0 {
					next = q.common(f, choices, "")
				} else {
					next = q.receiver(f, ret)
				}
				q.self = old
			} else {
				next = q.resolve(f, m.typ)
				next.instance = m.kind != pyNestedClass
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
	for _, members := range [][]pyMember{class.members, class.nested} {
		for _, member := range members {
			if !owner.skipOwn && visit(owner.file, class.name, member) {
				return true
			}
		}
	}
	if owner.instance && !owner.skipOwn && len(class.setup) != 0 && q.unittestCase(owner) {
		for _, field := range class.setup {
			if visit(owner.file, class.name, field) {
				return true
			}
		}
	}
	if len(class.bases) > 1 || owner.after != (protocol.Range{}) {
		ancestors, valid := q.ancestors(owner, make(map[pyDecl]bool))
		if !valid {
			return false
		}
		// An unrelated anchor, or one at the end of the MRO, has no
		// valid successor. Never fall back to the first matching name.
		ready := owner.after == (protocol.Range{})
		for _, base := range ancestors {
			if !ready {
				ready = base.file == owner.file && base.span == owner.after
				continue
			}
			c := base.file.py.classes[base.span]
			for _, members := range [][]pyMember{c.members, c.nested} {
				for _, m := range members {
					if visit(base.file, c.name, m) {
						return true
					}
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
	for _, star := range f.py.stars {
		dep := q.imported(f, star.module)
		lists := q.exportLists(dep, nil)
		q.moduleNames(dep, seen, func(name string) {
			if lists.public(name) {
				add(name)
			}
		})
	}
}
