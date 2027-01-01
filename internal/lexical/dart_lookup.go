package lexical

import (
	"context"
	"slices"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	"github.com/polymorphicat/one-lsp/internal/syntax"
)

type dartNode struct {
	file *file
	span protocol.Range
}

func (n dartNode) decl() dartDecl {
	if n.file == nil || n.file.dart == nil {
		return dartDecl{}
	}
	return n.file.dart.decls[n.span]
}
func (n dartNode) location() protocol.Location {
	if n.file == nil {
		return protocol.Location{}
	}
	return protocol.Location{URI: n.file.uri, Range: n.span}
}
func dartExport(f *file, key string) dartNode {
	if f != nil {
		if b, ok := f.exports[key]; ok && b.module == "" {
			return dartNode{f, b.span}
		}
	}
	return dartNode{}
}

// Resolve only reachable modules, carrying an explicit budget through type
// aliases, constructor calls and inheritance. No process-global symbol table.
type dartLookup struct {
	imported func(*file, string) *file
	steps    int
}

func newDartLookup(imported func(*file, string) *file) *dartLookup {
	return &dartLookup{imported: imported, steps: 256}
}
func (q *dartLookup) visible(f *file, prefix, name string) dartNode {
	return q.lookup(f, prefix, name, false)
}
func (q *dartLookup) lookup(f *file, prefix, name string, exported bool) dartNode {
	if f == nil || f.dart == nil || strings.HasPrefix(name, "_") {
		return dartNode{}
	}
	if exported {
		if _, ok := f.exports[name]; ok {
			return dartExport(f, name)
		}
	}
	var found dartNode
	var seen map[*file]bool
	var visit func(*file, bool)
	visit = func(src *file, reexport bool) {
		if src == nil || src.dart == nil || q.steps <= 0 {
			return
		}
		q.steps--
		for _, edge := range src.dart.edges {
			if edge.export != reexport || !edge.visible(name) || (!reexport && edge.prefix != prefix) {
				continue
			}
			dep := q.imported(src, edge.spec)
			if dep == nil || dep.dart == nil || dep == f || dep.uri == f.uri || seen[dep] {
				continue
			}
			if seen == nil {
				seen = make(map[*file]bool)
			}
			seen[dep] = true
			if b, ok := dep.exports[name]; ok {
				if b.module != "" || found.file != nil && found.file != dep {
					q.steps = 0
					return
				}
				found = dartNode{dep, b.span}
			} else if dep.dart.reexports {
				visit(dep, true)
			}
			if q.steps <= 0 {
				return
			}
		}
	}
	visit(f, exported)
	if q.steps <= 0 {
		return dartNode{}
	}
	return found
}

func (q *dartLookup) resolve(f *file, b binding) dartNode {
	if f == nil || f.dart == nil || q.steps <= 0 {
		return dartNode{}
	}
	q.steps--
	if b.module == "" {
		if b.span == (protocol.Range{}) {
			return dartNode{}
		}
		return dartNode{f, b.span}
	}
	if b.module != dartName {
		return dartNode{}
	}
	path, label, _ := strings.Cut(b.name, dartParameter)
	path, doc := strings.CutPrefix(path, dartDoc)
	path = strings.TrimSuffix(path, "?")
	first, rest, _ := strings.Cut(path, ".")
	root, call := strings.CutSuffix(first, "()")
	var current dartNode
	instance := false
	switch {
	case root == "?":
		// An inherited instance member has no declaration in the current scope.
		first, rest, _ = strings.Cut(rest, ".")
		root, call = strings.CutSuffix(first, "()")
		current = q.member(dartNode{f, b.span}, root, false, f)
		if current.file == nil {
			current = q.visible(f, "", root)
		}
	case b.span != (protocol.Range{}):
		current = dartNode{f, b.span}
		if root == "super" {
			current = q.parent(current)
		}
		instance = root == "this" || root == "super"
		if current.decl().kind == dartNamespace && rest != "" {
			first, rest, _ = strings.Cut(rest, ".")
			name, called := strings.CutSuffix(first, "()")
			current = q.visible(f, root, name)
			call = called
		}
	default:
		current = q.visible(f, "", root)
	}
	for current.file != nil && q.steps > 0 {
		if call && current.decl().kind == dartClass {
			if ctor, exists := current.file.exports[current.decl().key+".new"]; exists {
				if ctor.module != "" {
					return dartNode{}
				}
				current = dartNode{current.file, ctor.span}
			}
			instance = true
		}
		if rest == "" {
			break
		}
		if call && strings.HasPrefix(rest, dartCallback) {
			return q.inputOf(current, rest)
		}
		if call && dartValue(current) {
			ops, tail := dartProjectionSteps("", rest)
			current = q.callWith(current, ops)
			rest = tail
			if rest == "" {
				break
			}
			if current.file == nil {
				return dartNode{}
			}
			instance = true
		}
		var next string
		next, rest, _ = strings.Cut(rest, ".")
		step := next
		next, call = strings.CutSuffix(next, "()")
		if dartProjectionStep(next) {
			next, rest = dartProjectionSteps(next, rest)
			current = q.project(current, next)
			instance = true
			continue
		}
		static := current.decl().kind == dartClass && !instance
		owner := current
		current = q.member(owner, next, static, f)
		if current.file == nil && !static && dartIterableCallback(step, rest) {
			return q.project(owner, "*")
		}
		if current.file == nil && rest != "" && !static && dartSequenceStep(step) {
			current, rest = q.sequence(owner, step, rest)
			call = false
			instance = true
			continue
		}
		if doc && static && current.file == nil {
			// A Dartdoc link such as [Queue.add] can refer to an instance method.
			current = q.member(owner, next, false, f)
		}
		instance = false
	}
	if q.steps <= 0 {
		return dartNode{}
	}
	if label != "" {
		for _, param := range current.decl().params {
			if param.named && param.name == label {
				if r, ok := current.file.refAt(param.span.Start); ok {
					return q.resolve(current.file, r.target)
				}
			}
		}
		return dartNode{}
	}
	return current
}

func dartValue(node dartNode) bool {
	kind := node.decl().kind
	return kind == dartVariable || kind == dartField
}

func (q *dartLookup) callWith(receiver dartNode, ops string) dartNode {
	typ := q.resolve(receiver.file, receiver.decl().typ)
	if typ.file == nil {
		return dartNode{}
	}
	if _, ok := typ.file.dart.projections[typ.span]; ok {
		if ops != "" {
			ops = "." + ops
		}
		return q.project(typ, "()"+ops)
	}
	result := q.member(typ, "call", false, receiver.file)
	if ops != "" {
		return q.project(result, ops)
	}
	return result
}

func (q *dartLookup) parent(class dartNode) dartNode {
	parent := q.resolve(class.file, class.decl().typ)
	if parent.file != nil && parent.file.dart.bases[parent.span].alias {
		return q.nominal(parent)
	}
	return parent
}

func (q *dartLookup) class(n dartNode) dartNode {
	return q.classOf(n, false)
}

func (q *dartLookup) classOf(n dartNode, valueType bool) dartNode {
	for n.file != nil && q.steps > 0 {
		decl := n.decl()
		switch decl.kind {
		case dartClass:
			if n.file.dart.bases[n.span].alias {
				return q.nominal(n)
			}
			return n
		case dartConstructor:
			key, _, _ := strings.Cut(decl.key, ".")
			return dartExport(n.file, key)
		}
		if inputs := n.file.dart.arguments[n.span]; len(inputs) > 0 {
			if result, applied := q.genericResult(n, inputs); applied {
				return result
			}
		}
		if p, ok := n.file.dart.projections[n.span]; ok && p.layers == "" {
			return q.projectionValue(n.file, p, "")
		}
		src := n.file
		n = q.resolve(src, decl.typ)
		if valueType && decl.inferredReference {
			// A constructor tear-off, a method tear-off and a class literal
			// do not produce an instance of the declared result type.
			switch target := n.decl(); target.kind {
			case dartClass, dartConstructor:
				return dartNode{}
			case dartFunction, dartMethod:
				if !target.getter {
					return dartNode{}
				}
			}
		}
		if n.file == nil && q.steps > 0 {
			if parent, steps := dartProjectionSource(decl.typ, "", true); parent != decl.typ && steps != "" {
				return q.project(q.resolve(src, parent), steps)
			}
		}
		if strings.HasSuffix(decl.typ.name, "()") && dartValue(n) {
			n = q.callWith(n, "")
		}
	}
	return dartNode{}
}

func (q *dartLookup) member(receiver dartNode, name string, static bool, from *file) dartNode {
	owner := q.class(receiver)
	for owner.file != nil && q.steps > 0 {
		// Type parameters and local aliases can share a name with a top-level
		// class. Only the class owning an export may resolve through its member key.
		if dartExport(owner.file, owner.decl().key) != owner {
			return dartNode{}
		}
		if owner.file.uri != from.uri && strings.HasPrefix(name, "_") {
			return dartNode{}
		}
		if static {
			if ctor := dartExport(owner.file, owner.decl().key+".new."+name); ctor.file != nil {
				return ctor
			}
		}
		if m := dartExport(owner.file, owner.decl().key+"."+name); m.file != nil {
			if m.decl().static == static {
				return m
			}
			return dartNode{}
		}
		if static {
			break
		}
		owner = q.parent(owner)
	}
	return dartNode{}
}

func (idx *Index) DartSignature(loc protocol.Location) *syntax.Signature {
	n := dartNode{idx.files[protocol.FilePath(loc.URI)], loc.Range}
	decl := n.decl()
	switch decl.kind {
	case dartMethod, dartConstructor, dartFunction:
	default:
		return nil
	}
	sig := &syntax.Signature{Label: decl.label, Parameters: []syntax.Parameter{}}
	for _, p := range decl.params {
		sig.Parameters = append(sig.Parameters, syntax.Parameter{Label: p.label})
	}
	return sig
}

func (idx *Index) DartHover(uri string, at protocol.Position) *protocol.Hover {
	f := idx.files[protocol.FilePath(uri)]
	r, ok := f.refAt(at)
	if !ok {
		return nil
	}
	defs := idx.Definition(uri, at)
	if len(defs) != 1 {
		return nil
	}
	n := dartNode{idx.files[protocol.FilePath(defs[0].URI)], defs[0].Range}
	if label := n.decl().label; label != "" {
		return &protocol.Hover{Contents: label, Range: r.span}
	}
	return nil
}

// Member paths are dynamic, but a use cannot silently change spelling.
// Filtering by the final token keeps reverse lookups proportional to the
// candidates for this name, rather than resolving every path in every file.
func dartLeaf(path string) string {
	path = strings.TrimSuffix(path, "()")
	return path[strings.LastIndexAny(path, ".@")+1:]
}
func (f *dartFile) spelling(span protocol.Range) string {
	decl := f.decls[span]
	name := decl.key
	if decl.kind == dartConstructor {
		name = strings.TrimSuffix(name, ".new")
	}
	return dartLeaf(name)
}

// The SDK narrows references at the constructor declaration to its callers.
// At a class use (including Item()), references include type annotations,
// the unnamed constructor declaration and calls to that constructor.
func (idx *Index) dartReferences(ctx context.Context, uri string, at protocol.Position, def protocol.Location, include, local bool) []protocol.Location {
	n := dartNode{idx.files[protocol.FilePath(def.URI)], def.Range}
	if n.decl().kind == dartConstructor && uri == def.URI && def.Range.Contains(at) {
		return idx.referencesTo(ctx, uri, []protocol.Location{def}, include, local)
	}
	group := idx.dartRenameGroup(def)
	if len(group) == 1 {
		return idx.referencesTo(ctx, uri, group, include, local)
	}
	if n.decl().kind == dartConstructor {
		group[0], group[1] = group[1], group[0]
	}
	sites := idx.referencesTo(ctx, uri, group, true, local)
	if !include {
		sites = slices.DeleteFunc(sites, func(loc protocol.Location) bool { return loc == group[0] })
	}
	return sites
}

// Dart's unnamed constructor and class share a spelling. Definitions retain
// the exact target, but class references and rename must include both sites.
func (idx *Index) dartRenameGroup(def protocol.Location) []protocol.Location {
	n := dartNode{idx.files[protocol.FilePath(def.URI)], def.Range}
	d := n.decl()
	var other dartNode
	switch d.kind {
	case dartClass:
		other = dartExport(n.file, d.key+".new")
	case dartConstructor:
		if key, ok := strings.CutSuffix(d.key, ".new"); ok {
			other = dartExport(n.file, key)
		}
	}
	if other.file == nil {
		return []protocol.Location{def}
	}
	return []protocol.Location{def, other.location()}
}

// DartTypeDefinition follows an inferred constructor or explicit annotation
// in the same session. Built-in SDK symbols have no workspace declaration.
func (idx *Index) DartTypeDefinition(uri string, at protocol.Position, load func(string)) []protocol.Location {
	imported := idx.imported
	path := protocol.FilePath(uri)
	if load != nil {
		load(path)
		imported = idx.loadModule(load)
	}
	f := idx.files[path]
	if r, ok := f.refAt(at); ok {
		q := newDartLookup(imported)
		if owner := q.typeAt(f, r); owner.file != nil {
			return []protocol.Location{owner.location()}
		}
	}
	return []protocol.Location{}
}

// A callable name denotes the function itself. The result class belongs to
// the value obtained by a call, or to a getter read. A constructor's class
// token still names that class, while its optional suffix names a callable.
func (q *dartLookup) typeAt(f *file, r ref) dartNode {
	n := q.resolve(f, r.target)
	if n.file == nil {
		return dartNode{}
	}
	declaration := n.file == f && n.span == r.span
	switch d := n.decl(); d.kind {
	case dartFunction, dartMethod:
		if !d.getter || declaration {
			return dartNode{}
		}
	case dartConstructor:
		if strings.Contains(d.key, ".new.") || dartLeaf(r.target.name) == "new" {
			return dartNode{}
		}
	case dartClass:
		if declaration || n.file.dart.bases[n.span].alias {
			return dartNode{}
		}
	}
	return q.nominal(q.classOf(n, true))
}

// Module identities live only for one request. A package_config edit, a new
// buffer or a different snapshot may bind the same import to another file.
func cacheDartModules(imported func(*file, string) *file) func(*file, string) *file {
	type edge struct {
		from *file
		spec string
	}
	cache := make(map[edge]*file)
	return func(f *file, spec string) *file {
		key := edge{f, spec}
		if dep, known := cache[key]; known {
			return dep
		}
		dep := imported(f, spec)
		cache[key] = dep
		return dep
	}
}

// A barrel or a receiver's return type need not mention the member. Load
// those intermediate declarations through the same resolver as definition.
func (idx *Index) DartCallers(ctx context.Context, path, name string, load func(string)) {
	related := idx.RelatedFiles(path)
	imported := cacheDartModules(idx.loadModule(load))
	for candidate, f := range idx.files {
		if ctx != nil && ctx.Err() != nil {
			return
		}
		if f.dart == nil || !related(candidate) {
			continue
		}
		seen := make(map[binding]bool)
		for _, r := range f.refs {
			if r.target.module == "" || dartLeaf(r.target.name) != name || seen[r.target] {
				continue
			}
			seen[r.target] = true
			idx.resolveWith(f, r, imported)
		}
	}
}
