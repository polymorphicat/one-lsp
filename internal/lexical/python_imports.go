package lexical

import (
	"hash/maphash"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	ts "github.com/tree-sitter/go-tree-sitter"
)

const (
	pyQueryBudget = 96
	pyMethodOwner = "\x00python-method-owner"
	pyClassScope  = "\x00python-class-scope"
	pythonSuper   = "\x00python-super"
	pythonStar    = "\x00python-star"
)

func pythonChild(spec, name string) string {
	if strings.HasSuffix(spec, ".") {
		return spec + name
	}
	return spec + "." + name
}

// Only a literal __all__ gives us a complete list of public names. An unknown
// list disables star expansion, while explicit from-imports are unaffected.
func (b *builder) pyAll(rhs *ts.Node) {
	b.py.all = make(map[string]bool)
	if rhs == nil || rhs.Kind() != "tuple" && rhs.Kind() != "list" || rhs.NamedChildCount() > 4096 {
		return
	}
	names := make(map[string]bool)
	for i := uint(0); i < rhs.NamedChildCount(); i++ {
		n := rhs.NamedChild(i)
		if n.IsExtra() {
			continue
		}
		text := b.text(n)
		if n.Kind() != "string" || len(text) < 3 || text[0] != text[len(text)-1] || (text[0] != '\'' && text[0] != '"') || strings.ContainsAny(text[1:len(text)-1], "\\'\"") {
			return
		}
		names[text[1:len(text)-1]] = true
	}
	b.py.all = names
}

func (p *pyFile) public(name string) bool {
	if p.all != nil {
		return p.all[name]
	}
	return !strings.HasPrefix(name, "_")
}

func (b *builder) bindPython(u use, t binding, ok bool) (binding, bool) {
	if u.member == "" {
		if !ok && len(b.py.stars) > 0 {
			return binding{module: pythonStar, name: u.name}, true
		}
		return t, ok
	}
	if _, chain := b.pyPaths[u.span]; chain {
		return binding{module: pythonMember, name: u.member, span: u.span}, true
	}
	if !ok {
		return binding{}, false
	}
	if t.module != "" {
		return b.pyImportedMember(t, u.member), true
	}
	return binding{module: pythonMember, name: u.member, span: t.span}, true
}

func (b *builder) pyImportedMember(t binding, member string) binding {
	if t.name == "*" {
		t.name = member
		return t
	}
	// The imported name may be an object or a module. Keep the original
	// binding so the active session decides from its sources.
	if b.pyPaths == nil {
		b.pyPaths = make(map[protocol.Range]pyPath)
	}
	b.pyPaths[t.span] = pyPath{root: t}
	return binding{module: pythonMember, name: member, span: t.span}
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
		return q.export(f, t.name)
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
		recursive := found && def.module == t.module && def.name == t.name
		if !recursive {
			if hit := q.export(dep, t.name); hit.file != nil || found {
				return hit
			}
		}
	}
	return pyDecl{file: q.imported(f, pythonChild(t.module, t.name))}
}

func (q *pyLookup) export(f *file, name string) pyDecl {
	if f == nil || f.py == nil || q.budget <= 0 {
		return pyDecl{}
	}
	if b, ok := f.exports[name]; ok {
		return q.resolve(f, b)
	}
	for i := len(f.py.stars) - 1; i >= 0 && q.budget > 0; i-- {
		q.budget--
		dep := q.imported(f, f.py.stars[i])
		if dep != nil && dep.py != nil && dep.py.public(name) {
			if d := q.export(dep, name); d.file != nil {
				return d
			}
		}
	}
	return pyDecl{}
}

func (q *pyLookup) attribute(f *file, t binding) pyDecl {
	owner := q.receiver(f, pyPath{root: binding{span: t.span}})
	if owner.file == nil {
		return pyDecl{}
	}
	if owner.span == (protocol.Range{}) {
		return q.export(owner.file, t.name)
	}
	var hit pyDecl
	q.members(owner, make(map[pyDecl]bool), func(mf *file, class string, m pyMember) bool {
		if t.name != m.name {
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
