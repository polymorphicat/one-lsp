package lexical

import (
	"hash/maphash"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

const (
	pyQueryBudget = 96
	pyMethodOwner = "\x00python-method-owner"
	pyClassScope  = "\x00python-class-scope"
	pyGlobal      = "\x00python-global"
	pyNonlocal    = "\x00python-nonlocal"
	pythonSuper   = "\x00python-super"
	pythonStar    = "\x00python-star"
)

func pythonChild(spec, name string) string {
	if strings.HasSuffix(spec, ".") {
		return spec + name
	}
	return spec + "." + name
}

type pyStar struct {
	module string
	at     protocol.Position
}

// A star import can replace an earlier module binding, but never a local
// parameter or variable. Decide which public names it supplies at query time.
func (b *builder) pyVisible(u use, t binding, ok bool) (binding, bool) {
	stars := b.py.stars
	if len(stars) == 0 || ok && b.top.names[u.name] != t {
		return t, ok
	}
	// Module statements run in order. Names inside a function can refer to
	// an import below the function body, so only limit top-level lookups.
	var before protocol.Range
	if u.scope == b.top {
		before = u.span
	}
	if !ok || protocol.Compare(t.span.Start, stars[len(stars)-1].at) < 0 ||
		before != (protocol.Range{}) && protocol.Compare(before.Start, t.span.Start) < 0 {
		return binding{module: pythonStar, name: u.name, span: before}, true
	}
	return t, ok
}

func (b *builder) bindPython(u use, t binding, ok bool) (binding, bool) {
	// Resolve explicit directives after the complete enclosing body has
	// been scanned. A captured variable may be declared below a nested def.
	redirectedWrite := pyRedirect(t) && t.span != (protocol.Range{})
	if t.module == pyNonlocal {
		ok = false
		for s := u.scope; s != nil && s != b.top; s = s.parent {
			if parent, found := s.names[u.name]; found && parent.module != pyNonlocal {
				t, ok = parent, true
				break
			}
		}
		if !ok {
			return binding{}, false
		}
	}
	if t.module == pyGlobal {
		t, ok = b.top.names[u.name]
	}
	t, ok = b.pyVisible(u, t, ok)
	if redirectedWrite && (!ok || t.module != "") {
		// Rebinding a module or enclosing import does not write the
		// exporting file. Only a proven local write can answer F12.
		return binding{module: ambiguous}, true
	}
	if u.member == "" {
		return t, ok
	}
	if _, chain := b.pyPaths[u.span]; chain {
		return binding{module: pythonMember, name: u.member, span: u.span}, true
	}
	if !ok {
		return binding{}, false
	}
	if t.module != "" {
		return b.pyImportedMember(t, u.member, u.span), true
	}
	return binding{module: pythonMember, name: u.member, span: t.span}, true
}

func (b *builder) pyImportedMember(t binding, member string, span protocol.Range) binding {
	if t.name == "*" {
		t.name = member
		return t
	}
	// The imported name may be an object or a module. Keep the original
	// binding so the active session decides from its sources.
	if b.pyPaths == nil {
		b.pyPaths = make(map[protocol.Range]pyPath)
	}
	// A wildcard has no import token specific to this receiver.
	if t.module != pythonStar {
		span = t.span
	}
	b.pyPaths[span] = pyPath{root: t}
	return binding{module: pythonMember, name: member, span: span}
}

// Share a strict budget across bases, chained calls and re-exports, including
// cycles in partially edited source. No resolved paths survive a request.
func (q *pyLookup) resolve(f *file, t binding) pyDecl {
	if f == nil || f.py == nil || t == (binding{}) || q.budget <= 0 {
		return pyDecl{}
	}
	q.budget--
	switch t.module {
	case "":
		if t.name != "" {
			return q.export(f, t.name)
		}
		return pyDecl{file: f, span: t.span}
	case pythonStar:
		return q.exportBefore(f, t.name, t.span.End)
	case pythonSuper:
		return pyDecl{file: f, span: t.span, skipOwn: true, instance: true}
	case pythonMember:
		return q.attribute(f, t)
	case ambiguous:
		return pyDecl{}
	}
	dep := q.imported(f, t.module)
	if t.name == "*" || t.name == "" {
		return pyDecl{file: dep}
	}
	if dep != nil && dep.py != nil {
		// A package may import its own submodule in __init__.py.
		def, found := dep.exports[t.name]
		// Identical relative specifiers in different packages can lead
		// to different files. Only the same file proves a self-import.
		recursive := dep == f && found && def.module == t.module && def.name == t.name
		if !recursive {
			if hit := q.export(dep, t.name); hit.file != nil || found {
				return hit
			}
		}
	}
	return pyDecl{file: q.imported(f, pythonChild(t.module, t.name))}
}

func (q *pyLookup) export(f *file, name string) pyDecl {
	return q.exportBefore(f, name, protocol.Position{})
}

func (q *pyLookup) exportBefore(f *file, name string, before protocol.Position) pyDecl {
	if f == nil || f.py == nil || q.budget <= 0 {
		return pyDecl{}
	}
	explicit, declared := f.exports[name]
	if before != (protocol.Position{}) && protocol.Compare(explicit.span.Start, before) >= 0 {
		declared = false
	}
	for i := len(f.py.stars) - 1; i >= 0 && q.budget > 0; i-- {
		star := f.py.stars[i]
		if before != (protocol.Position{}) && protocol.Compare(star.at, before) >= 0 {
			continue
		}
		if declared && (explicit.module == ambiguous || protocol.Compare(explicit.span.Start, star.at) > 0) {
			break
		}
		q.budget--
		dep := q.imported(f, star.module)
		if dep != nil && dep.py != nil && q.exportLists(dep, nil).public(name) {
			_, bound := dep.exports[name]
			if d := q.export(dep, name); d.file != nil || bound || dep.py.all != nil {
				return d
			}
		}
	}
	if declared {
		if first, conditional := f.py.primary[explicit.span]; conditional {
			q.exportChoices(f, first, explicit)
			return pyDecl{} // a rename or type inference needs a unique binding
		}
		return q.resolve(f, explicit)
	}
	return pyDecl{}
}

func (q *pyLookup) attribute(f *file, t binding) pyDecl {
	if choices := f.py.choices[t.span]; len(choices) != 0 {
		return q.common(f, choices, t.name)
	}
	return q.member(q.receiver(f, pyPath{root: binding{span: t.span}}), t.name)
}

func (q *pyLookup) member(owner pyDecl, name string) pyDecl {
	if owner.file == nil {
		return pyDecl{}
	}
	if owner.span == (protocol.Range{}) {
		return q.export(owner.file, name)
	}
	var hit pyDecl
	q.members(owner, make(map[pyDecl]bool), func(mf *file, class string, m pyMember) bool {
		if name != m.name {
			return false
		}
		hit = pyDecl{file: mf, span: m.span}
		return true
	})
	return hit
}

func (q *pyLookup) target(f *file, t binding) protocol.Location {
	if t.module == "" {
		return protocol.Location{URI: f.uri, Range: t.span}
	}
	d := q.resolve(f, t)
	if d.file == nil {
		return protocol.Location{}
	}
	return protocol.Location{URI: d.file.uri, Range: d.span}
}

// Built once when an immutable file is installed, including SQLite restores.
// It can only reject absent spellings. Hash collisions still go through
// the normal binding checks and cannot create a reference or an edit.
var pyNameSeed = maphash.MakeSeed()

func (p *pyFile) noteExternal(name string) {
	h := maphash.String(pyNameSeed, name)
	p.externalNames[h&7] |= 1 << ((h >> 3) & 63)
}

func (p *pyFile) mayUse(name string) bool {
	h := maphash.String(pyNameSeed, name)
	return p.externalNames[h&7]&(1<<((h>>3)&63)) != 0
}

func (p *pyFile) mayUseAny(names map[string]bool) bool {
	for name := range names {
		if p.mayUse(name) {
			return true
		}
	}
	return false
}

// A caller of a re-exported binding may know its alias alone. Filter by every
// reachable spelling before walking import graphs. The filter cannot create
// a reference. A surviving candidate must still resolve to the same location.
func (idx *Index) pythonSpellings(target protocol.Location, related func(string) bool) map[string]bool {
	if target.Range == (protocol.Range{}) {
		return nil
	}
	name := idx.LookupName(protocol.FilePath(target.URI), target.Range.Start)
	if name == "" {
		return nil
	}
	aliases := make(map[string][]string)
	for path, f := range idx.files {
		if f.py == nil || !related(path) {
			continue
		}
		for alias, t := range f.exports {
			if t.module != "" && t.name != "" && t.name != "*" && alias != t.name {
				aliases[t.name] = append(aliases[t.name], alias)
			}
		}
	}
	names := map[string]bool{name: true}
	queue := []string{name}
	for len(queue) > 0 {
		name, queue = queue[0], queue[1:]
		for _, alias := range aliases[name] {
			if !names[alias] {
				names[alias] = true
				queue = append(queue, alias)
			}
		}
	}
	return names
}
