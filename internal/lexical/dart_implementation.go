package lexical

import (
	"context"
	"slices"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	ts "github.com/tree-sitter/go-tree-sitter"
)

// Superclass lookup remains independent of interfaces and mixins. These
// additional edges are for traversing subtypes, not for ordinary member lookup.
type dartBases struct {
	alias  bool
	others []binding
}

func (d *dartScanner) classBases(id, decl, base *ts.Node) {
	var parents dartBases
	if base == nil {
		base = decl // An enum can mix in a type without an extends clause.
	}
	parents.others = d.baseList(parents.others, dartChild(base, "mixins"))
	parents.others = d.baseList(parents.others, dartChild(decl, "interfaces"))
	d.addBases(id, parents)
}

func (d *dartScanner) addBases(id *ts.Node, bases dartBases) {
	if id == nil || id.IsMissing() {
		return
	}
	if d.dart.bases == nil {
		d.dart.bases = map[protocol.Range]dartBases{}
	}
	d.dart.bases[d.span(id)] = bases
}

// A generic's arguments are nested nodes, not additional parents. Keep
// qualified spellings until all local declarations and prefixes are known.
func (d *dartScanner) baseList(out []binding, n *ts.Node) []binding {
	if n == nil || n.HasError() {
		return out
	}
	for i := uint(0); i < n.NamedChildCount(); i++ {
		part := n.NamedChild(i)
		if part.Kind() != "type_identifier" {
			continue
		}
		name := d.text(part)
		if dartQualified(part) {
			name = d.text(dartPrev(part)) + "." + name
		} else if next := dartNext(part); next != nil && dartQualified(next) {
			continue
		}
		out = append(out, binding{name: name})
	}
	return out
}

func (d *dartScanner) classAlias(n, id *ts.Node) {
	if n.HasError() {
		return
	}
	// Only a nominal right hand side can participate in a subtype path.
	// Function and record typedefs have separate type semantics.
	for i := uint(0); i < n.ChildCount(); i++ {
		if n.Child(i).Kind() != "=" {
			continue
		}
		target := dartNext(n.Child(i))
		if target == nil || target.Kind() != "type_identifier" {
			return
		}
		name := d.text(target)
		if next := dartNext(target); next != nil && dartQualified(next) {
			name += "." + d.text(next)
			target = next
		}
		if next := dartNext(target); next != nil && next.Kind() != "type_arguments" {
			return
		}
		// A right hand side that depends on a type variable cannot be
		// resolved by looking for a top-level class with the same name.
		if params := dartChild(n, "type_parameters"); params != nil {
			root, _, _ := strings.Cut(name, ".")
			for i := uint(0); i < params.NamedChildCount(); i++ {
				if t := params.NamedChild(i); t.Kind() == "type_parameter" && d.text(dartChild(t, "type_identifier")) == root {
					return
				}
			}
		}
		d.addBases(id, dartBases{alias: true, others: []binding{{name: name}}})
		return
	}
}

// Every edge must resolve to a unique exported type. Local shadowing,
// duplicate imports and circular typedefs cannot introduce a subtype.
func (q *dartLookup) nominal(n dartNode) dartNode {
	for n.file != nil && q.steps > 0 {
		decl := n.decl()
		if decl.kind != dartClass || dartExport(n.file, decl.key) != n {
			break
		}
		bases, ok := n.file.dart.bases[n.span]
		if !ok {
			break
		}
		if !bases.alias {
			return n
		}
		if len(bases.others) != 1 {
			break
		}
		n = q.resolve(n.file, bases.others[0])
	}
	return dartNode{}
}

// Constructors navigate to subclasses. An instance member instead selects
// declarations of that member on subtypes, omitting inherited copies.
func (idx *Index) DartImplementations(ctx context.Context, uri string, at protocol.Position, load func(string), candidates func(string) bool) []protocol.Location {
	out := []protocol.Location{}
	path := protocol.FilePath(uri)
	if ctx != nil && ctx.Err() != nil {
		return out
	}
	imports := idx.imported
	if load != nil {
		load(path)
		imports = idx.loadModule(load)
	}
	f := idx.files[path]
	r, ok := f.refAt(at)
	if !ok || f.dart == nil {
		return out
	}
	imported := cacheDartModules(imports)
	q := newDartLookup(imported)
	node := q.resolve(f, r.target)
	decl := node.decl()
	if node.file == nil || dartExport(node.file, decl.key) != node {
		return out
	}
	var owner dartNode
	var member string
	switch decl.kind {
	case dartClass:
		owner = node
	case dartConstructor:
		owner = q.class(node)
	case dartMethod:
		name, leaf, ok := strings.Cut(decl.key, ".")
		if !ok || decl.static {
			return out
		}
		owner = dartExport(node.file, name)
		member = leaf
	default:
		return out
	}
	owner = q.nominal(owner)
	related := idx.RelatedFiles(path)
	if owner.file == nil || !related(protocol.FilePath(owner.file.uri)) {
		return out
	}

	// The first reverse scan is deliberately delayed until the caller
	// resolves to a class or instance method. Module resolution below may
	// load additional files, so traverse a stable list of candidate units.
	if ctx != nil && ctx.Err() != nil || candidates != nil && !candidates(path) {
		return out
	}
	var units []*file
	for candidate, unit := range idx.files {
		if ctx != nil && ctx.Err() != nil {
			return nil
		}
		if unit.dart != nil && len(unit.dart.bases) > 0 && related(candidate) {
			units = append(units, unit)
		}
	}
	children := map[dartNode][]dartNode{}
	for _, unit := range units {
		for span, bases := range unit.dart.bases {
			if ctx != nil && ctx.Err() != nil {
				return nil
			}
			child := dartNode{unit, span}
			d := child.decl()
			if bases.alias || dartExport(unit, d.key) != child {
				continue
			}
			add := func(parent binding) {
				query := newDartLookup(imported)
				base := query.nominal(query.resolve(unit, parent))
				if base.file != nil && base != child {
					children[base] = append(children[base], child)
				}
			}
			if d.typ != (binding{}) {
				add(d.typ)
			}
			for _, parent := range bases.others {
				add(parent)
			}
		}
	}

	seen := map[dartNode]bool{owner: true}
	queue := []dartNode{owner}
	for i := 0; i < len(queue); i++ {
		if ctx != nil && ctx.Err() != nil {
			return nil
		}
		for _, child := range children[queue[i]] {
			if seen[child] {
				continue
			}
			seen[child] = true
			queue = append(queue, child)
			if member == "" {
				out = append(out, child.location())
				continue
			}
			if strings.HasPrefix(member, "_") && child.file != owner.file {
				continue
			}
			hit := dartExport(child.file, child.decl().key+"."+member)
			if override := hit.decl(); override.kind == dartMethod && !override.static {
				out = append(out, hit.location())
			}
		}
	}
	slices.SortFunc(out, func(a, b protocol.Location) int {
		if n := strings.Compare(a.URI, b.URI); n != 0 {
			return n
		}
		return protocol.Compare(a.Range.Start, b.Range.Start)
	})
	return out
}
