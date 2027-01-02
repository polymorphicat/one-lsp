package lexical

import (
	"path/filepath"
	"strconv"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	ts "github.com/tree-sitter/go-tree-sitter"
)

// Only relative include paths enter imports. Keep the module owning each
// include, export permissions and using clauses in the same cached scan.
const (
	juliaEdge   = "\x00jlEdge"
	juliaExport = "\x00jlExport"
	juliaUsing  = "\x00jlUsing"
	juliaGlobal = "\x00jlGlobal"
	juliaModule = "\x00jlModule"
)

func (j *juliaScanner) include(n *ts.Node, s *scope) bool {
	owner, global := j.owners[s]
	if !global {
		return false
	}
	fn := n.NamedChild(0)
	if fn == nil || fn.Kind() != "identifier" || j.text(fn) != "include" || n.HasError() {
		return false
	}
	if _, shadowed := s.names["include"]; shadowed {
		return false
	}
	p := n.Parent()
	if p == nil || p.Kind() != "source_file" && !(p.Kind() == "block" && p.Parent() != nil && p.Parent().Kind() == "module_definition") {
		return false
	}
	args := juliaChild(n, "argument_list")
	if args == nil || args.NamedChildCount() != 1 || n.NamedChildCount() != 2 {
		return false
	}
	literal := args.NamedChild(0)
	if literal.Kind() != "string_literal" || literal.NamedChildCount() != 1 || literal.NamedChild(0).Kind() != "content" {
		return false
	}
	spec := j.text(literal.NamedChild(0))
	if j.text(literal) != "\""+spec+"\"" || filepath.IsAbs(spec) ||
		strings.ContainsAny(spec, "\x00\\:\r\n$") || !strings.HasSuffix(spec, ".jl") {
		return false
	}
	j.exports[juliaEdge+strconv.Itoa(len(j.file.imports))] = binding{module: included, name: owner, span: j.span(literal)}
	j.module(literal, spec)
	return true
}

func (j *juliaScanner) bindUse(u use) (binding, bool) {
	s := u.scope
	for s.parent != nil {
		if target, ok := s.names[u.name]; ok {
			if target.module != juliaGlobal {
				// A local receiver can be any Julia object. Its fields are
				// never inferred from the spelling of a global module.
				return target, u.member == "" && target.module != ambiguous
			}
			for s.parent != nil {
				s = s.parent
			}
			break
		}
		s = s.parent
	}
	owner := j.owners[s]
	target, known := s.names[u.name]
	if target.module == ambiguous {
		return binding{}, false
	}
	key := owner + u.name
	if target.module == included {
		if s == u.scope && protocol.Compare(target.span.Start, u.span.Start) > 0 {
			return binding{}, false
		}
		key = target.name
	} else if !known && len(j.file.imports) == 0 && j.exports[juliaUsing+owner].name == "" {
		// Top-level code can be evaluated inside another file's module.
		// Keep the unresolved spelling, never a cached parent or destination.
		if s != j.top || u.member != "" {
			return binding{}, false
		}
	}
	if u.member != "" {
		key += "." + u.member
	}
	if known && target.module == "" && u.member == "" && len(j.file.imports) == 0 {
		return target, s != u.scope || protocol.Compare(target.span.Start, u.span.Start) <= 0
	}
	t := binding{module: included, name: key}
	if s == u.scope {
		t.span = u.span
	}
	return t, true
}

// A leading dot selects a module in this scope. Package names and upward
// searches would require an environment or the including file's context.
func (j *juliaScanner) directive(n *ts.Node, s *scope) {
	owner, global := j.owners[s]
	if !global || n.HasError() {
		return
	}
	for i := uint(0); i < n.NamedChildCount(); i++ {
		part := n.NamedChild(i)
		if part.IsExtra() {
			continue
		}
		var alias *ts.Node
		if part.Kind() == "import_alias" {
			alias = juliaLast(part)
			part = part.NamedChild(0)
		}
		path := part
		if part.Kind() == "selected_import" {
			path = part.NamedChild(0)
		}
		if path == nil || path.Kind() != "import_path" || !strings.HasPrefix(j.text(path), ".") || strings.HasPrefix(j.text(path), "..") {
			j.externalNames(s, owner, part, alias)
			continue
		}
		key := owner
		var last *ts.Node
		for k := uint(0); k < path.NamedChildCount(); k++ {
			id := path.NamedChild(k)
			if id.Kind() != "identifier" {
				return
			}
			if last != nil {
				key += "."
			}
			key += j.text(id)
			j.reference(id, binding{module: included, name: key, span: j.span(id)})
			last = id
		}
		if last == nil {
			continue
		}
		if part.Kind() == "selected_import" {
			for k := uint(1); k < part.NamedChildCount(); k++ {
				id := part.NamedChild(k)
				var as *ts.Node
				if id.Kind() == "import_alias" {
					as = juliaLast(id)
					id = id.NamedChild(0)
				}
				if id != nil && id.Kind() == "identifier" {
					name := key + "." + j.text(id)
					j.reference(id, binding{module: included, name: name, span: j.span(id)})
					j.importName(s, id, as, name)
				}
			}
		} else if alias != nil || path.NamedChildCount() > 1 {
			j.importName(s, last, alias, key)
		} else if n.Kind() == "using_statement" {
			t := j.exports[juliaUsing+owner]
			if t.name != "" {
				t.name += "\x00"
			}
			t.module = included
			t.span = j.span(last)
			t.name += j.text(last)
			j.exports[juliaUsing+owner] = t
		}
	}
}

// An explicitly imported name must not pick up an unrelated declaration
// from an included file when its external package cannot be resolved.
func (j *juliaScanner) externalNames(s *scope, owner string, part, alias *ts.Node) {
	hide := func(id *ts.Node) {
		if id != nil && id.Kind() == "identifier" {
			name := j.text(id)
			s.put(name, binding{module: ambiguous})
			j.exports[owner+name] = binding{module: ambiguous}
		}
	}
	switch {
	case alias != nil:
		hide(alias)
	case part.Kind() == "selected_import":
		for i := uint(1); i < part.NamedChildCount(); i++ {
			id := part.NamedChild(i)
			if id.Kind() == "import_alias" {
				id = juliaLast(id)
			}
			hide(id)
		}
	case part.Kind() == "import_path":
		hide(juliaLast(part))
	default:
		hide(part)
	}
}

func (j *juliaScanner) importName(s *scope, id, alias *ts.Node, key string) {
	t := binding{module: included, name: key, span: j.span(id)}
	if alias != nil {
		if alias.Kind() != "identifier" {
			return
		}
		j.reference(alias, t)
		id = alias
	}
	name := j.text(id)
	if old, exists := s.names[name]; exists {
		if old.module == included && old.name == key {
			return
		}
		t = binding{module: ambiguous}
	}
	j.declareBinding(s, name, j.span(id), t)
}

// A declaration can be in a module block or a file included from that
// block. A file included by another module does not participate.
type juliaDecl struct {
	file *file
	key  string
	span protocol.Range
}

type juliaLookup struct {
	outer    *file
	include  protocol.Range
	start    *file
	at       protocol.Range
	imported func(*file, string) *file
	budget   int
	active   map[*file]bool
}

func (q *juliaLookup) visible(f *file, span protocol.Range) bool {
	if q.at == (protocol.Range{}) {
		return true // A function body can refer to later globals.
	}
	if f == q.outer {
		return protocol.Compare(span.Start, q.include.Start) <= 0
	}
	return f != q.start || protocol.Compare(span.Start, q.at.Start) <= 0
}

// Bound both cycles and branching include graphs. An incomplete path or
// multiple definitions cannot authorize a result from another branch.
func (q *juliaLookup) direct(f *file, owner, name string) (juliaDecl, bool) {
	var match juliaDecl
	if f == nil || f.partial || q.budget <= 0 || q.active[f] {
		return match, false
	}
	q.budget--
	key := owner + name
	if t, exists := f.exports[key]; exists && q.visible(f, t.span) {
		if t.module != "" {
			return juliaDecl{}, false
		}
		match = juliaDecl{f, key, t.span}
	}
	for i, spec := range f.imports {
		edge, ok := f.exports[juliaEdge+strconv.Itoa(i)]
		if !ok || edge.name != owner || !q.visible(f, edge.span) {
			continue
		}
		q.active[f] = true
		child, valid := q.direct(q.imported(f, spec), "", name)
		delete(q.active, f)
		if !valid || child.file != nil && match.file != nil && child != match {
			return juliaDecl{}, false
		}
		if child.file != nil {
			match = child
		}
	}
	return match, true
}

func (q *juliaLookup) lookup(f *file, owner, name string) (juliaDecl, bool) {
	match, ok := q.direct(f, owner, name)
	if !ok || match.file != nil {
		return match, ok
	}
	// Bare using imports only names explicitly exported by that module.
	if using := f.exports[juliaUsing+owner]; using.name != "" && q.visible(f, using.span) {
		for _, module := range strings.Split(using.name, "\x00") {
			m, valid := q.direct(f, owner, module)
			if !valid || m.file == nil || m.file.exports[juliaModule+m.key].module != juliaModule {
				return juliaDecl{}, false
			}
			if m.file.exports[juliaExport+m.key+"."+name].module != juliaExport {
				continue
			}
			candidate, valid := q.direct(m.file, m.key+".", name)
			if !valid || candidate.file == nil || match.file != nil && match != candidate {
				return juliaDecl{}, false
			}
			match = candidate
		}
	}
	return match, true
}

func (idx *Index) juliaIncluded(start *file, target binding, imported func(*file, string) *file) protocol.Location {
	q := juliaLookup{start: start, at: target.span, imported: imported, budget: 256, active: make(map[*file]bool)}
	f, owner, path := start, "", target.name
	if juliaUnbound(start, target) {
		if parent, edge := idx.juliaParent(start); parent != nil {
			q.outer, q.include = parent, edge.span
			f, owner = parent, edge.name
		}
	}
	for path != "" {
		name, rest, more := strings.Cut(path, ".")
		decl, valid := q.lookup(f, owner, name)
		if !valid || decl.file == nil {
			break
		}
		if !more {
			return protocol.Location{URI: decl.file.uri, Range: decl.span}
		}
		if decl.file.exports[juliaModule+decl.key].module != juliaModule {
			break
		}
		f, owner, path = decl.file, decl.key+".", rest
	}
	return protocol.Location{}
}

// A callback parameter, a generic function without methods or a variable
// cannot supply a concrete implementation.
func (idx *Index) JuliaImplementation(uri string, at protocol.Position) []protocol.Location {
	defs := idx.Definition(uri, at)
	if len(defs) != 1 {
		return nil
	}
	f := idx.files[protocol.FilePath(defs[0].URI)]
	if f == nil || f.lang != "julia" {
		return nil
	}
	defined := func(items []symbol) bool {
		for _, item := range items {
			if item.kind == 12 && item.span == defs[0].Range {
				return true
			}
		}
		return false
	}
	if defined(f.outline) {
		return defs
	}
	for _, group := range f.members {
		if defined(group.items) {
			return defs
		}
	}
	return nil
}
