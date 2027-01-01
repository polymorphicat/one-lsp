package lexical

import (
	"slices"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	ts "github.com/tree-sitter/go-tree-sitter"
)

// Explicit unions are different from speculative branches in a value flow.
// Retain the unresolved type names, never a jump to a file of a different revision.
func (b *builder) pyUnionTypes(typ *ts.Node, s *scope) []binding {
	if typ == nil || typ.HasError() || typ.EndByte()-typ.StartByte() > 1024 {
		return nil
	}
	var arms []binding
	var visit func(*ts.Node, int) bool
	visit = func(n *ts.Node, depth int) bool {
		if depth > 12 || n == nil || len(arms) >= 4 {
			return false
		}
		args, start := n, uint(0)
		switch n.Kind() {
		case "type", "parenthesized_expression":
			return n.NamedChildCount() == 1 && visit(n.NamedChild(0), depth+1)
		case "identifier", "attribute":
			t, ok := b.pyNamedType(b.text(n), s)
			if !ok || t.name == "*" || t.module == ambiguous {
				return false
			}
			if t.module == pythonStar && s == b.top {
				t.span = b.span(n)
			}
			arms = append(arms, t)
			return true
		case "binary_operator":
			if b.text(n.ChildByFieldName("operator")) != "|" {
				return false
			}
		case "generic_type":
			if n.NamedChildCount() != 2 || b.pyTypingName(n.NamedChild(0), s) != "Union" {
				return false
			}
			args = n.NamedChild(1)
		case "subscript":
			if b.pyTypingName(n.ChildByFieldName("value"), s) != "Union" {
				return false
			}
			start = 1
		default:
			return false
		}
		for i := start; i < args.NamedChildCount(); i++ {
			item := args.NamedChild(i)
			if !item.IsExtra() && !visit(item, depth+1) {
				return false
			}
		}
		return true
	}
	if !visit(typ, 0) || len(arms) < 2 {
		return nil
	}
	return arms
}

func (d pyDecl) class() bool {
	if d.file == nil || d.file.py == nil || d.file.partial {
		return false
	}
	_, ok := d.file.py.classes[d.span]
	return ok
}

func (idx *Index) pyNavigator(load func(string)) pyLookup {
	q := pyLookup{imported: idx.imported, budget: pyQueryBudget}
	if load != nil {
		q.imported = idx.loadModule(load)
	}
	return q
}

// Fail closed when an arm has no known class or the member is absent. A
// shared inherited declaration occurs only once, in annotation order.
func (q *pyLookup) unionSites(f *file, arms []binding, member string) []protocol.Location {
	var out []protocol.Location
	for _, a := range arms {
		d := q.resolve(f, a)
		if !d.class() {
			return nil
		}
		if member != "" {
			d.instance = true
			d = q.member(d, member)
		}
		if d.file == nil || d.file.partial || d.span == (protocol.Range{}) {
			return nil
		}
		loc := protocol.Location{URI: d.file.uri, Range: d.span}
		if !slices.Contains(out, loc) {
			out = append(out, loc)
		}
	}
	return out
}

// Navigation may display several proven targets. A rename or a diagnostic
// must still establish a unique binding through the ordinary resolver.
func (idx *Index) PythonDefinition(uri string, at protocol.Position, load func(string)) []protocol.Location {
	f := idx.files[protocol.FilePath(uri)]
	r, ok := f.refAt(at)
	if !ok || f.py == nil || f.partial {
		return nil
	}
	if r.target.module == "" || r.target.module == ambiguous {
		if writes, tracked := f.py.reaching[r.span]; tracked {
			sites := make([]protocol.Location, 0, len(writes))
			for _, span := range writes {
				sites = append(sites, protocol.Location{URI: f.uri, Range: span})
			}
			return sites
		}
	}
	return idx.pyDeclaration(f, r, load)
}

// A declaration identifies the lexical variable across all its writes.
func (idx *Index) PythonDeclaration(uri string, at protocol.Position, load func(string)) []protocol.Location {
	f := idx.files[protocol.FilePath(uri)]
	r, ok := f.refAt(at)
	if !ok || f.py == nil || f.partial {
		return nil
	}
	return idx.pyDeclaration(f, r, load)
}

func (idx *Index) pyDeclaration(f *file, r ref, load func(string)) []protocol.Location {
	q := idx.pyNavigator(load)
	if t := r.target; t.module == pythonMember && len(f.py.unions[t.span]) != 0 {
		return q.unionSites(f, f.py.unions[t.span], t.name)
	}
	if t := r.target; t.module != "" && t.module != pythonMember && t.name != "*" {
		q.destinations = []protocol.Location{}
	}
	if loc := q.target(f, r.target); loc.URI != "" {
		return []protocol.Location{loc}
	}
	return q.destinations
}

func (idx *Index) PythonTypeDefinition(uri string, at protocol.Position, load func(string)) []protocol.Location {
	f := idx.files[protocol.FilePath(uri)]
	r, ok := f.refAt(at)
	if !ok || f.py == nil || f.partial {
		return nil
	}
	q := idx.pyNavigator(load)
	d := q.resolve(f, r.target)
	if d.file == nil || d.file.py == nil {
		return nil
	}
	if arms := d.file.py.unions[d.span]; len(arms) != 0 {
		return q.unionSites(d.file, arms, "")
	}
	d = q.value(d)
	if !d.class() || q.dynamic {
		return nil
	}
	return []protocol.Location{{URI: d.file.uri, Range: d.span}}
}
