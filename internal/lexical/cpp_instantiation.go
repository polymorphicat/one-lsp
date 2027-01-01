package lexical

import (
	"bytes"
	"context"
	"slices"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	ts "github.com/tree-sitter/go-tree-sitter"
)

// A qualified spelling can differ from one declaration to the next.
// Compare named parameter and result types by their actual declaration.
// Only represent simple values and single pointers to those values.
type cppBoundType struct {
	builtin           string
	named             protocol.Location
	pointer, constant bool
}

func (q *cppCompletion) boundType(u *cppUnit, typ *ts.Node) cppBoundType {
	if typ == nil || typ.HasError() {
		return cppBoundType{}
	}
	for typ != nil && typ.Kind() == "qualified_identifier" {
		typ = typ.ChildByFieldName("name")
	}
	if typ == nil {
		return cppBoundType{}
	}
	if typ.Kind() == "primitive_type" || typ.Kind() == "sized_type_specifier" {
		return cppBoundType{builtin: u.text(typ)}
	}
	if typ.Kind() != "type_identifier" {
		return cppBoundType{}
	}
	r, ok := u.refAt(u.span(typ).Start)
	if !ok {
		return cppBoundType{}
	}
	var loc protocol.Location
	switch r.target.module {
	case "":
		if a, b := r.target.span.Start, r.span.Start; a.Line > b.Line || a.Line == b.Line && a.Character >= b.Character {
			return cppBoundType{}
		}
		loc = protocol.Location{URI: u.uri, Range: r.target.span}
	case included:
		defs := q.nativeDefinitions(u.file, u.nativeUse(r))
		if len(defs) != 1 {
			return cppBoundType{}
		}
		loc = defs[0]
	default:
		return cppBoundType{}
	}
	// A macro or a variable can have the expected spelling as well. A
	// recovering parser may index an enum as a value, so inspect that
	// declaration in the same projected source before accepting it.
	dst := q.files[protocol.FilePath(loc.URI)]
	if dst == nil {
		return cppBoundType{}
	}
	if slices.ContainsFunc(dst.outline, func(s symbol) bool { return s.kind == 5 && s.span == loc.Range }) {
		return cppBoundType{named: loc}
	}
	if !dst.partial || q.hints == nil {
		return cppBoundType{}
	}
	v := u
	if dst != u.file {
		v = &cppUnit{file: dst, src: q.hints.source(dst)}
		defer func() {
			if v.tree != nil {
				v.tree.Close()
			}
		}()
	}
	id := q.identifierAt(v, loc.Range.Start)
	if id == nil || id.Parent() == nil || id.Parent().Kind() != "enum_specifier" || id.Parent().ChildByFieldName("body") == nil || unknownNativeCondition(id, v.src, nil) {
		return cppBoundType{}
	}
	return cppBoundType{named: loc}
}

func (q *cppCompletion) boundParameter(u *cppUnit, p *ts.Node) cppBoundType {
	if p == nil || p.HasError() || p.Kind() != "parameter_declaration" && p.Kind() != "type_descriptor" || u.qualifier(p, "volatile") {
		return cppBoundType{}
	}
	typ := p.ChildByFieldName("type")
	t := q.boundType(u, typ)
	if t == (cppBoundType{}) {
		return t
	}
	if d := p.ChildByFieldName("declarator"); d != nil && d.Kind() != "identifier" {
		if d.Kind() != "pointer_declarator" && d.Kind() != "abstract_pointer_declarator" || cppChildKind(d, "type_qualifier") {
			return cppBoundType{}
		}
		if x := d.ChildByFieldName("declarator"); x != nil && x.Kind() != "identifier" {
			return cppBoundType{}
		}
		t.pointer = true
		t.constant = u.qualifier(p, "const")
	}
	return t
}

// An argument may be wrapped in a transparent alias such as Alias<T> = T.
// Do not treat wrappers that transform T as equivalent pointer types.
func (q *cppMemberLookup) boundArgument(u *cppUnit, n *ts.Node) cppBoundType {
	if n.Kind() != "identifier" || q.macroShadow(u, n) {
		return cppBoundType{}
	}
	p, d := u.receiverDeclaration(n)
	if p == nil || p.Kind() != "parameter_declaration" || p.HasError() || unknownNativeCondition(p, u.src, nil) || u.qualifier(p, "volatile") {
		return cppBoundType{}
	}
	typ := p.ChildByFieldName("type")
	if name, desc := cppOneType(u, typ); desc != nil && d != nil && d.Kind() == "identifier" && q.identityTemplate(u, typ, name) {
		p = desc
	}
	return q.boundParameter(u, p)
}

func (u *cppUnit) intArgument(fn *ts.Node) string {
	if fn == nil || fn.Kind() != "template_function" || fn.HasError() {
		return ""
	}
	args := fn.ChildByFieldName("arguments")
	if args == nil || args.NamedChildCount() != 1 || args.NamedChild(0).Kind() != "number_literal" {
		return ""
	}
	value := u.text(args.NamedChild(0))
	if cppNumberType(value) != "int" {
		return ""
	}
	return value
}

// Explicit instantiation is distinct from explicit specialization. Require
// an extern declaration and a matching instantiation definition, both for
// this literal and both adjacent to their primary function template.
func (idx *Index) cppInstantiatedBody(ctx context.Context, caller *file, use ref, decl protocol.Location, read func(string) []byte, load CPPBodySearch) protocol.Location {
	if load != nil && !load(protocol.FilePath(caller.uri), "", CPPArgumentHeaders) {
		return decl
	}
	q, u, id := idx.cppMemberSite(ctx, caller, use.span.Start, read)
	defer q.close()
	if id == nil || id.Kind() != "identifier" || q.macroShadow(u, id) {
		return decl
	}
	value := u.intArgument(id.Parent())
	if value == "" {
		return decl
	}
	call := nativeQualifiedName(id.Parent()).Parent()
	if call == nil || call.Kind() != "call_expression" || call.HasError() {
		return decl
	}
	args := call.ChildByFieldName("arguments")
	if args == nil || args.NamedChildCount() > 16 {
		return decl
	}
	path := protocol.FilePath(decl.URI)
	h := idx.files[path]
	if !slices.Contains(q.walkHeaders(u.file, q.visible, true), h) {
		return decl
	}
	header := &cppUnit{file: h, src: q.hints.source(h)}
	if len(header.src) == 0 {
		return decl
	}
	hid := q.identifierAt(header, decl.Range.Start)
	if header.tree != nil {
		defer header.tree.Close()
	}
	name, signature := q.instantiatedSignature(header, hid, value, false)
	if name == "" || !caller.cppQualifiedName(use, name) || len(signature) != 1+int(args.NamedChildCount()) {
		return decl
	}
	for i, want := range signature[1:] {
		if got := q.boundArgument(u, args.NamedChild(uint(i))); got != want {
			return decl
		}
	}
	if load != nil && !load(path, name, CPPFunctionBodies) {
		return decl
	}
	return q.separateBody(decl, name, 4<<20-len(header.src), read, func(body *cppUnit) (protocol.Location, bool) {
		binding := body.exports[name]
		if binding.module != "" {
			return protocol.Location{}, false
		}
		match := cppCompletion{nativeLookup: q.nativeLookup, ctx: ctx}
		match.hints = match.projection(body, len(body.imports), read)
		bid := match.identifierAt(body, binding.span.Start)
		found, types := match.instantiatedSignature(body, bid, value, true)
		if found != name || !slices.Equal(signature, types) {
			return protocol.Location{}, false
		}
		return protocol.Location{URI: body.uri, Range: body.span(bid)}, true
	})
}

func (q *cppCompletion) instantiatedSignature(u *cppUnit, id *ts.Node, value string, body bool) (string, []cppBoundType) {
	if id == nil || id.Kind() != "identifier" || id.Parent() == nil || id.Parent().Kind() != "function_declarator" || unknownNativeCondition(id, u.src, nil) {
		return "", nil
	}
	d := id.Parent()
	decl := d.Parent()
	if decl == nil || d.HasError() || d.NamedChildCount() != 2 || (body && decl.Kind() != "function_definition") || (!body && decl.Kind() != "declaration") || cppChildKind(decl, "storage_class_specifier") || cppChildKind(decl, "type_qualifier") {
		return "", nil
	}
	outer := decl.Parent()
	if outer == nil || outer.Kind() != "template_declaration" || outer.NamedChildCount() != 2 || d.EndByte()-outer.StartByte() > 4096 {
		return "", nil
	}
	tpl := outer.ChildByFieldName("parameters")
	if tpl == nil || tpl.NamedChildCount() != 1 || tpl.HasError() {
		return "", nil
	}
	p := tpl.NamedChild(0)
	if p.Kind() != "parameter_declaration" || u.prototypeParameter(p) != "int" {
		return "", nil
	}
	name := u.prototypeName(outer, id)
	if b := u.exports[name]; name == "" || b.module != "" || b.span != u.span(id) {
		return "", nil
	}
	result := decl.ChildByFieldName("type")
	types := []cppBoundType{q.boundType(u, result)}
	params := d.ChildByFieldName("parameters")
	if types[0] == (cppBoundType{}) || params == nil || params.NamedChildCount() > 16 || cppChildKind(params, "...") {
		return "", nil
	}
	for i := uint(0); i < params.NamedChildCount(); i++ {
		t := q.boundParameter(u, params.NamedChild(i))
		if t == (cppBoundType{}) {
			return "", nil
		}
		types = append(types, t)
	}
	found := false
	for n, count := outer.NextNamedSibling(), 0; n != nil; n, count = n.NextNamedSibling(), count+1 {
		if count > 64 {
			return "", nil
		}
		if n.Kind() == "comment" {
			continue
		}
		if n.Kind() != "template_instantiation" {
			// A specialization or a second declaration can alter which
			// template this value denotes.
			if n.Kind() == "template_declaration" && bytes.Contains(u.src[n.StartByte():n.EndByte()], u.src[id.StartByte():id.EndByte()]) {
				return "", nil
			}
			break
		}
		inst := n.ChildByFieldName("declarator")
		if n.HasError() || n.NamedChildCount() != 2 || inst == nil || inst.Kind() != "function_declarator" || inst.NamedChildCount() != 2 || n.EndByte()-n.StartByte() > 4096 {
			return "", nil
		}
		fn := inst.ChildByFieldName("declarator")
		if fn == nil || u.text(fn.ChildByFieldName("name")) != u.text(id) || u.intArgument(fn) != value {
			continue
		}
		start := bytes.LastIndexByte(u.src[:n.StartByte()], '\n') + 1
		prefix := strings.TrimSpace(string(u.src[start:n.StartByte()]))
		if found || body && prefix != "" || !body && prefix != "extern" || unknownNativeCondition(n, u.src, nil) {
			return "", nil
		}
		typ := n.ChildByFieldName("type")
		if typ == nil || u.text(typ) != u.text(result) && q.boundType(u, typ) != types[0] {
			return "", nil
		}
		actual := inst.ChildByFieldName("parameters")
		if actual == nil || actual.NamedChildCount() != params.NamedChildCount() || cppChildKind(actual, "...") {
			return "", nil
		}
		for i := uint(0); i < params.NamedChildCount(); i++ {
			a, b := u.prototypeParameter(actual.NamedChild(i)), u.prototypeParameter(params.NamedChild(i))
			if a == "" || a != b || actual.NamedChild(i).Kind() != "parameter_declaration" {
				return "", nil
			}
		}
		found = true
	}
	if !found {
		return "", nil
	}
	return name, types
}
