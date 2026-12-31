package lexical

import (
	"bytes"
	"context"
	"slices"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	ts "github.com/tree-sitter/go-tree-sitter"
)

// An intact expression in a recovering translation unit can still name an
// unambiguous member. Use only visible records, never a global name search.
// A navigation result here cannot establish the complete set of edits.
type cppMemberLookup struct {
	cppCompletion
	headers   []*file
	visible   int
	loaded    map[*file]bool
	site      *ts.Node
	enclosing *cppEnclosing
}

type cppAccess struct {
	name             string
	args, explicit   *ts.Node
	constant, static bool
}

func (idx *Index) cppClassQualifier(f *file, r ref) bool {
	use := f.nativeUse(r)
	last := strings.LastIndex(use.name, "::")
	if last <= 0 {
		return false
	}
	use.name = use.name[:last]
	headers := (nativeLookup{Index: idx}).headersThrough(f, use.visible)
	for name := range use.names() {
		for _, h := range headers {
			if _, ok := h.exports[name]; ok {
				return true
			}
		}
	}
	return false
}

func (idx *Index) cppDirectMember(ctx context.Context, f *file, at protocol.Position, read func(string) []byte) protocol.Location {
	q := cppMemberLookup{
		cppCompletion: cppCompletion{nativeLookup: nativeLookup{Index: idx, edges: map[*file][]*file{}}, ctx: ctx, budget: 64},
		loaded:        map[*file]bool{},
	}
	defer q.close()
	u, off := idx.cppSiteUnit(f, at, read)
	if u == nil {
		return protocol.Location{}
	}
	q.units = append(q.units, u)
	q.visible = u.visibleImports(at)
	q.hints = q.projection(u, q.visible, read)
	q.headers = q.hints.files
	root := q.parse(u)
	if root == nil {
		return protocol.Location{}
	}
	id := root.NamedDescendantForByteRange(uint(off), uint(off+1))
	if id == nil || id.Parent() == nil || unknownNativeCondition(id, u.src, nil) {
		return protocol.Location{}
	}
	// The persisted file has no reference for the name of a definition
	// inside a previously undecidable group. Reuse the same full signature
	// check as the ordinary implementation-to-declaration path.
	if u.file != f && id.Kind() == "identifier" {
		if loc := q.headerPrototype(u, id, q.visible); loc.URI != "" {
			return loc
		}
	}
	q.site = id
	if id.Kind() == "field_identifier" && id.Parent().Kind() == "field_initializer" {
		return q.initializedField(u, id)
	}
	access, typ := q.accessAt(u, id)
	if typ == "" || len(typ) > 512 {
		return protocol.Location{}
	}
	record, _, _ := strings.Cut(strings.TrimPrefix(typ, "::"), "<")
	return q.memberLocation(q.resolveAccess(record, access, uint(off)))
}

// The left-hand name in C::C(int x) : x(x) names a direct, nonstatic
// member of C. The argument may instead be a local parameter. Require an
// exact constructor declaration in the same header as the record.
func (q *cppMemberLookup) initializedField(u *cppUnit, id *ts.Node) protocol.Location {
	init := id.Parent()
	list := init.Parent()
	if init.HasError() || init.NamedChild(0) == nil || init.NamedChild(0).Id() != id.Id() ||
		list == nil || list.Kind() != "field_initializer_list" || list.Parent() == nil {
		return protocol.Location{}
	}
	fn := list.Parent()
	if fn.Kind() != "function_definition" || fn.ChildByFieldName("type") != nil {
		return protocol.Location{}
	}
	ctor, params := declarator(fn.ChildByFieldName("declarator"))
	if ctor == nil || params == nil {
		return protocol.Location{}
	}
	owner, ok := strings.CutSuffix(u.text(nativeQualifiedName(ctor)), "::"+u.text(ctor))
	if !ok || !strings.HasSuffix("::"+owner, "::"+u.text(ctor)) {
		return protocol.Location{}
	}
	c := q.visibleRecord(u.enclosingNamespace(fn)+owner, id.StartByte())
	if c.node == nil || q.headerPrototype(u, ctor, q.visible).URI != c.u.uri {
		return protocol.Location{}
	}
	name := u.text(id)
	if _, pending := slices.BinarySearch(c.u.pending, name); pending {
		return protocol.Location{}
	}
	var loc protocol.Location
	counts := c.fields(false, true, func(n, d, decl *ts.Node, kind int) {
		if kind == 5 && c.u.text(n) == name && !decl.HasError() && !c.u.storageClass(decl, "static") {
			loc = protocol.Location{URI: c.u.uri, Range: c.u.span(n)}
		}
	})
	if counts[name] != 1 {
		return protocol.Location{}
	}
	return loc
}

func (q *cppMemberLookup) accessAt(u *cppUnit, id *ts.Node) (cppAccess, string) {
	a := cppAccess{name: u.text(id)}
	expr := id.Parent()
	if expr.Kind() == "template_method" || expr.Kind() == "template_function" {
		a.explicit = expr.ChildByFieldName("arguments")
		if a.explicit == nil || a.explicit.HasError() || expr.Parent() == nil {
			return a, ""
		}
		expr = expr.Parent()
	}
	var typ string
	switch expr.Kind() {
	case "field_expression":
		receiver := expr.ChildByFieldName("argument")
		if receiver == nil || id.Kind() != "field_identifier" || expr.HasError() {
			return a, ""
		}
		typ = cppReceiver(q.objectType(u, receiver, 0), u.text(expr.ChildByFieldName("operator")))
		typ, a.constant = strings.CutPrefix(typ, "const ")
	case "call_expression":
		fn := expr.ChildByFieldName("function")
		if fn == nil || fn.Id() != id.Id() || id.Kind() != "identifier" {
			return a, ""
		}
		r, ok := u.refAt(u.span(id).Start)
		if !ok || r.target.module != included {
			return a, ""
		}
		env := q.enclosingMethod()
		typ, a.constant, a.static = env.name, env.constant, env.static
		expr = id
	case "qualified_identifier":
		expr = nativeQualifiedName(expr)
		if expr.HasError() || id.Kind() != "identifier" || expr.StartByte() >= id.StartByte() {
			return a, ""
		}
		owner, ok := strings.CutSuffix(string(u.src[expr.StartByte():id.StartByte()]), "::")
		if !ok || owner == "" {
			return a, ""
		}
		// An initializer or discarded recovery node can look qualified
		// while having no indexed name binding at all.
		r, ok := u.refAt(u.span(id).Start)
		if !ok || r.target.module != included || r.target.name != owner+"::"+a.name {
			return a, ""
		}
		typ = owner
		if !strings.HasPrefix(owner, "::") {
			scope := u.enclosingNamespace(id)
			for scope == "::" || strings.HasSuffix(scope, "::::") {
				if _, shadow := u.exports[scope+owner]; shadow {
					return a, ""
				}
				scope = strings.TrimSuffix(scope, "::")
			}
			typ = scope + owner
		}
		a.static = true
	default:
		return a, ""
	}
	if parent := expr.Parent(); parent != nil && parent.Kind() == "call_expression" {
		fn := parent.ChildByFieldName("function")
		a.args = parent.ChildByFieldName("arguments")
		if fn == nil || fn.Id() != expr.Id() || a.args == nil || a.args.HasError() || a.args.NamedChildCount() > 64 {
			return a, ""
		}
	} else if a.static || a.explicit != nil {
		return a, ""
	}
	return a, typ
}

// A bare parameter type can be declared in an enclosing namespace. Use
// the lexical type binding to prove that scope, without removing qualifiers
// from explicitly qualified types or searching by leaf name.
func (q *cppMemberLookup) boundRecordName(u *cppUnit, id *ts.Node, typ string) string {
	decl, _ := u.receiverDeclaration(id)
	if decl == nil {
		return typ
	}
	t := decl.ChildByFieldName("type")
	if t == nil || t.Kind() != "type_identifier" {
		return typ
	}
	r, ok := u.refAt(u.span(t).Start)
	if !ok || r.target.module != included {
		return typ
	}
	loc := q.nativeDefinitions(u.file, u.nativeUse(r))
	if len(loc) != 1 {
		return typ
	}
	target := q.files[protocol.FilePath(loc[0].URI)]
	for _, sym := range target.outline {
		if sym.kind == 5 && sym.span == loc[0].Range && (sym.name == r.target.name || strings.HasSuffix(sym.name, "::"+r.target.name)) {
			suffix := typ[len(strings.TrimRight(typ, "*")):]
			if strings.HasPrefix(typ, "const ") {
				return "const " + sym.name + suffix
			}
			return sym.name + suffix
		}
	}
	return typ
}

func (q *cppMemberLookup) visibleRecord(record string, off uint) cppRecord {
	if record == "" || len(record) > 512 || !q.collectRecords(record) {
		return cppRecord{}
	}
	c := q.record(record)
	f := q.units[0].file
	if c.node == nil || c.node.Kind() == "alias_declaration" || c.u.file == f && c.node.StartByte() >= off {
		return cppRecord{}
	}
	if !q.definiteHeader(f, c.u.file, q.visible, q.headers) {
		return cppRecord{}
	}
	return c
}

func (q *cppMemberLookup) resolveAccess(record string, a cppAccess, off uint) cppMember {
	for range 8 {
		c := q.visibleRecord(record, off)
		if c.node == nil {
			return cppMember{}
		}
		if hit, shadow := q.chooseMember(c, a); shadow {
			return hit
		}
		record = c.singleBase()
		if record == "" {
			break
		}
	}
	return cppMember{}
}

// A using-declaration or a second base can introduce an overload not in
// the direct record. Resolve inheritance only through one public edge.
func (c cppRecord) singleBase() string {
	body := c.node.ChildByFieldName("body")
	if body == nil || cppChildKind(body, "using_declaration") || cppChildKind(body, "preproc_if") || cppChildKind(body, "preproc_ifdef") {
		return ""
	}
	for i := uint(0); i < c.node.NamedChildCount(); i++ {
		base := c.node.NamedChild(i)
		if base.Kind() != "base_class_clause" || cppChildKind(base, ",") {
			continue
		}
		owner := ""
		c.publicBases(func(name string) {
			if macroIdentifier(name) {
				owner = c.ns + name
			}
		})
		return owner
	}
	return ""
}

func (q *cppMemberLookup) collectRecords(record string) bool {
	if i := strings.LastIndex(record, "::"); i >= 0 {
		record = record[i+2:]
	}
	leaf := []byte(record)
	for _, h := range q.headers[1:] {
		if q.ctx != nil && q.ctx.Err() != nil {
			return false
		}
		data := q.hints.source(h)
		if data == nil {
			return false
		}
		if q.loaded[h] || !bytes.Contains(data, leaf) {
			continue
		}
		if len(q.units) >= 96 {
			return false
		}
		q.loaded[h] = true
		q.units = append(q.units, &cppUnit{file: h, src: data})
	}
	return true
}

func (c cppRecord) accepts(d, decl *ts.Node, a cppAccess) bool {
	_, params := declarator(d)
	if params == nil || params.HasError() || cppChildKind(params.Parent(), "ref_qualifier") || cppChildKind(params.Parent(), "requires_clause") {
		return false
	}
	if a.static && !c.u.storageClass(decl, "static") {
		return false
	}
	if a.explicit != nil {
		tpl := decl.Parent()
		if tpl == nil || tpl.Kind() != "template_declaration" {
			return false
		}
		types := tpl.ChildByFieldName("parameters")
		if types == nil || types.NamedChildCount() != a.explicit.NamedChildCount() || cppChildKind(tpl, "requires_clause") {
			return false
		}
		for i := uint(0); i < types.NamedChildCount(); i++ {
			if (types.NamedChild(i).Kind() == "type_parameter_declaration") != (a.explicit.NamedChild(i).Kind() == "type_descriptor") {
				return false
			}
		}
	}
	if params.NamedChildCount() != a.args.NamedChildCount() {
		return false
	}
	for i := uint(0); i < params.NamedChildCount(); i++ {
		p := params.NamedChild(i)
		if p.Kind() != "parameter_declaration" || p.IsExtra() {
			return false
		}
		switch a.args.NamedChild(i).Kind() {
		case "string_literal", "raw_string_literal", "concatenated_string", "null":
			if numericType(c.u.text(p.ChildByFieldName("type"))) && !cppChildKind(p, "pointer_declarator") && !cppChildKind(p, "abstract_pointer_declarator") {
				return false
			}
		}
	}
	return true
}
