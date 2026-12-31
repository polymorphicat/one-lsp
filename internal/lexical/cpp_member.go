package lexical

import (
	"bytes"
	"context"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	ts "github.com/tree-sitter/go-tree-sitter"
)

// An intact expression in a recovering translation unit can still name an
// unambiguous member. Use only visible records, never a global name search.
// A navigation result here cannot establish the complete set of edits.
type cppMemberLookup struct {
	cppCompletion
	headers []*file
	visible int
	loaded  map[*file]bool
}

type cppAccess struct {
	name              string
	args, explicit    *ts.Node
	constant, static  bool
	requireProjection bool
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

func (idx *Index) cppDirectMember(ctx context.Context, f *file, at protocol.Position, read func(string) []byte, methods bool) protocol.Location {
	q := cppMemberLookup{
		cppCompletion: cppCompletion{nativeLookup: nativeLookup{Index: idx, edges: map[*file][]*file{}}, ctx: ctx, budget: 64},
		visible:       f.visibleImports(at), loaded: map[*file]bool{},
	}
	defer q.close()
	u := &cppUnit{file: f, src: read(protocol.FilePath(f.uri))}
	q.units = append(q.units, u)
	if len(u.src) > 4<<20 {
		return protocol.Location{}
	}
	off, ok := protocol.Offset(string(u.src), at)
	if !ok || off >= len(u.src) {
		return protocol.Location{}
	}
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
	access, typ := q.accessAt(u, id)
	access.requireProjection = !methods && access.args != nil
	if typ == "" || len(typ) > 512 {
		return protocol.Location{}
	}
	record, _, _ := strings.Cut(strings.TrimPrefix(typ, "::"), "<")
	return q.resolveAccess(record, access, uint(off))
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
		if receiver == nil || receiver.Kind() != "identifier" || id.Kind() != "field_identifier" || expr.HasError() {
			return a, ""
		}
		typ = cppReceiver(q.receiverVariable(u, receiver, false), u.text(expr.ChildByFieldName("operator")))
		typ, a.constant = strings.CutPrefix(typ, "const ")
		if typ != "" {
			typ = q.boundRecordName(u, receiver, typ)
		}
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
			return sym.name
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

func (q *cppMemberLookup) resolveAccess(record string, a cppAccess, off uint) protocol.Location {
	for range 8 {
		c := q.visibleRecord(record, off)
		if c.node == nil || a.requireProjection && !q.hints.projected[c.u.file] {
			return protocol.Location{}
		}
		var match protocol.Location
		all := c.publicFields(a.constant, func(id, d, decl *ts.Node, kind int) {
			if c.u.text(id) != a.name || (kind == 2) != (a.args != nil) || decl.HasError() {
				return
			}
			if a.args != nil && !c.accepts(d, decl, a) {
				return
			}
			match = protocol.Location{URI: c.u.uri, Range: c.u.span(id)}
			if kind == 2 && decl.Kind() != "function_definition" {
				match = q.memberBody(c, id, match)
			}
		})
		if all[a.name] == 1 {
			return match
		}
		if all[a.name] > 0 {
			return protocol.Location{}
		}
		record = c.singleBase()
		if record == "" {
			break
		}
	}
	return protocol.Location{}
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
