package lexical

import (
	"bytes"
	"slices"
	"strings"

	ts "github.com/tree-sitter/go-tree-sitter"
)

// A capturing lambda has no function-pointer conversion. Accept a local
// non-generic void lambda only when every parameter binds to the type in
// the callback signature and the wrapper exposes a converting constructor.
func (q *cppMemberLookup) callbackValue(u *cppUnit, n *ts.Node, h *cppUnit, p *ts.Node) bool {
	value := u.vars[u.locals[u.span(n)]]
	x := value.value
	if x == nil || value.typ != "auto" || x.Kind() != "lambda_expression" || x.HasError() || x.NamedChildCount() != 3 || unknownNativeCondition(x, u.src, nil) || q.macroShadow(u, n) {
		return false
	}
	captures, d, body := x.ChildByFieldName("captures"), x.ChildByFieldName("declarator"), x.ChildByFieldName("body")
	if captures == nil || captures.NamedChildCount() == 0 || d == nil || d.NamedChildCount() != 1 || body == nil || bytes.Contains(u.src[body.StartByte():body.EndByte()], []byte("return")) {
		return false
	}
	typ := p.ChildByFieldName("type")
	name, arg := cppOneType(h, typ)
	if arg == nil || h.prototypeParameter(p) != h.text(typ) || arg.NamedChildCount() != 2 || h.text(arg.ChildByFieldName("type")) != "void" {
		return false
	}
	fn := arg.ChildByFieldName("declarator")
	if fn == nil || fn.Kind() != "abstract_function_declarator" || fn.NamedChildCount() != 1 {
		return false
	}
	want, got := fn.ChildByFieldName("parameters"), d.ChildByFieldName("parameters")
	if want == nil || got == nil || want.NamedChildCount() != got.NamedChildCount() || want.NamedChildCount() > 16 || cppChildKind(want, "...") || cppChildKind(got, "...") {
		return false
	}
	for i := uint(0); i < want.NamedChildCount(); i++ {
		t := q.boundParameter(h, want.NamedChild(i))
		if t == (cppBoundType{}) || t != q.boundParameter(u, got.NamedChild(i)) {
			return false
		}
	}
	c := q.typeDeclarationFor(h, typ, name, cppFunctionArgument)
	return c.node != nil && q.acceptsLambda(c)
}

func (q *cppMemberLookup) acceptsLambda(c cppRecord) bool {
	u, record := c.u, c.node
	if cppChildKind(record, "base_class_clause") {
		return false
	}
	name := u.text(record.ChildByFieldName("name").ChildByFieldName("name"))
	tpl := record.Parent().ChildByFieldName("parameters")
	ret, pack := u.text(tpl.NamedChild(0).NamedChild(0)), u.text(tpl.NamedChild(1).NamedChild(0))
	callable := false
	counts := c.declarators(true, cppPublic, true, func(_ *ts.Node, d, decl *ts.Node, kind int) {
		if kind != 2 || d.Kind() != "function_declarator" || d.HasError() || !u.qualifier(d, "const") || d.NamedChildCount() != 3 || u.text(decl.ChildByFieldName("type")) != ret || decl.Parent().Kind() == "template_declaration" {
			return
		}
		params := d.ChildByFieldName("parameters")
		if params == nil || params.NamedChildCount() != 1 {
			return
		}
		param := params.NamedChild(0)
		callable = param.Kind() == "variadic_parameter_declaration" && u.text(param.ChildByFieldName("type")) == pack && !cppChildKind(param, "type_qualifier")
	})
	if !callable || counts["operator()"] != 1 {
		return false
	}
	body := record.ChildByFieldName("body")
	public := record.Kind() == "struct_specifier"
	found := false
	for i := uint(0); i < body.NamedChildCount(); i++ {
		top := body.NamedChild(i)
		switch top.Kind() {
		case "access_specifier":
			public = u.text(top) == "public"
			continue
		case "preproc_if", "preproc_ifdef", "using_declaration":
			return false
		}
		decl := top
		if top.Kind() == "template_declaration" && top.NamedChildCount() > 0 {
			decl = top.NamedChild(top.NamedChildCount() - 1)
		}
		d := decl.ChildByFieldName("declarator")
		if d == nil || d.Kind() != "function_declarator" || u.text(d.ChildByFieldName("declarator")) != name {
			continue
		}
		params := d.ChildByFieldName("parameters")
		if params == nil || params.NamedChildCount() != 1 {
			return false
		}
		arg := params.NamedChild(0)
		r := arg.ChildByFieldName("declarator")
		// Neither a copy constructor nor a pointer parameter can take a
		// capturing lambda directly.
		if u.text(arg.ChildByFieldName("type")) == name || r != nil && r.Kind() == "pointer_declarator" {
			continue
		}
		if found || !public || top.Kind() != "template_declaration" || cppChildKind(top, "requires_clause") || d.NamedChildCount() != 2 || decl.StartByte() != d.StartByte() || cppChildKind(decl, "delete_method_clause") {
			return false
		}
		types := top.ChildByFieldName("parameters")
		if types == nil || types.HasError() || types.NamedChildCount() == 0 || types.NamedChildCount() > 2 || types.NamedChild(0).Kind() != "type_parameter_declaration" {
			return false
		}
		param := u.text(types.NamedChild(0).NamedChild(0))
		if param == "" || u.text(arg.ChildByFieldName("type")) != param || !u.qualifier(arg, "const") || u.qualifier(arg, "volatile") || r == nil || r.Kind() != "reference_declarator" || u.text(r.Child(0)) != "&" {
			return false
		}
		if r.HasError() && !q.trailingAnnotation(u, r) {
			return false
		}
		if types.NamedChildCount() == 2 && !q.voidCallbackConstraint(c, types.NamedChild(1), param, ret, pack) {
			return false
		}
		found = true
	}
	return found
}

// Tree-sitter may read a trailing lifetime annotation as the parameter
// name. Permit only a visible, verified attribute after a real name.
func (q *cppMemberLookup) trailingAnnotation(u *cppUnit, r *ts.Node) bool {
	if r.NamedChildCount() != 2 || !r.NamedChild(0).IsError() || !macroIdentifier(u.text(r.NamedChild(0))) || r.NamedChild(1).Kind() != "identifier" {
		return false
	}
	m := q.hints.marker(u.text(r.NamedChild(1)), 0)
	if m.owner == nil || m.specifier || m.namespace {
		return false
	}
	pos := u.span(r).Start
	if m.owner == u.file {
		return m.line < pos.Line
	}
	return slices.Contains(q.walkHeaders(u.file, u.visibleImports(pos), true), m.owner)
}

// The void branch of enable_if is true independently of the conversion
// trait. The other default parameter may only compute an invocation
// result for this exact const callable and argument pack.
func (q *cppMemberLookup) voidCallbackConstraint(c cppRecord, opt *ts.Node, param, ret, pack string) bool {
	u := c.u
	name, arg := cppOneType(u, opt.ChildByFieldName("default_type"))
	if opt.Kind() != "optional_type_parameter_declaration" || arg == nil || strings.Join(strings.Fields(u.text(arg)), "") != "const"+param+"&" {
		return false
	}
	body := c.node.ChildByFieldName("body")
	var alias *ts.Node
	for i := uint(0); i < body.NamedChildCount(); i++ {
		node := body.NamedChild(i)
		if node.Kind() != "template_declaration" || node.NamedChildCount() != 2 {
			continue
		}
		d := node.NamedChild(1)
		if d.Kind() == "alias_declaration" && u.text(d.ChildByFieldName("name")) == name {
			if alias != nil || node.HasError() || node.StartByte() > opt.StartByte() {
				return false
			}
			alias = d
		}
	}
	if alias == nil {
		return false
	}
	types := alias.Parent().ChildByFieldName("parameters")
	if types == nil || types.NamedChildCount() != 2 || types.NamedChild(0).Kind() != "type_parameter_declaration" || types.NamedChild(1).Kind() != "optional_type_parameter_declaration" {
		return false
	}
	f := u.text(types.NamedChild(0).NamedChild(0))
	fr := u.text(types.NamedChild(1).ChildByFieldName("name"))
	result := types.NamedChild(1).ChildByFieldName("default_type")
	if f == "" || fr == "" || result == nil {
		return false
	}
	rhs := strings.Join(strings.Fields(u.text(alias.ChildByFieldName("type"))), "")
	if rhs != "typenamestd::enable_if<std::is_void<"+ret+">::value||std::is_convertible<"+fr+","+ret+">::value>::type" {
		return false
	}
	base, args, ok := strings.Cut(strings.Join(strings.Fields(u.text(result)), ""), "<")
	if !ok || args != f+","+pack+"&&...>" {
		return false
	}
	if base == "std::invoke_result_t" {
		return true
	}
	return q.invocationAlias(u, result, base)
}

// A portability header may re-export std::invoke_result_t in one
// configuration and implement it via decltype in another. If the
// condition is unknown, require the same invocation in both arms.
func (q *cppMemberLookup) invocationAlias(u *cppUnit, at *ts.Node, base string) bool {
	sep := strings.LastIndex(base, "::")
	if sep < 0 || !q.collectRecords(base) {
		return false
	}
	leaf := []byte(base[sep+2:])
	if len(leaf) == 0 {
		return false
	}
	visible := q.walkHeaders(u.file, u.visibleImports(u.span(at).Start), true)
	var source *cppUnit
	var group uintptr
	arms, budget := 0, 256
	for _, v := range q.units {
		if !slices.Contains(visible, v.file) {
			continue
		}
		for from := 0; from < len(v.src); {
			next := bytes.Index(v.src[from:], leaf)
			if next < 0 {
				break
			}
			start := from + next
			from = start + len(leaf)
			budget--
			if budget < 0 || q.ctx != nil && q.ctx.Err() != nil {
				return false
			}
			root := q.parse(v)
			if root == nil {
				return false
			}
			id := root.NamedDescendantForByteRange(uint(start), uint(from))
			if id == nil || id.StartByte() != uint(start) || id.EndByte() != uint(from) {
				continue
			}
			n := nativeQualifiedName(id).Parent()
			if n == nil || n.Kind() != "alias_declaration" && n.Kind() != "using_declaration" || v.enclosingScope(n, true)+string(leaf) != base {
				continue
			}
			if n.HasError() || source != nil && source != v || v.file == u.file && n.StartByte() >= at.StartByte() {
				return false
			}
			switch n.Kind() {
			case "using_declaration":
				if strings.Join(strings.Fields(v.text(n)), "") != "usingstd::invoke_result_t;" {
					return false
				}
			case "alias_declaration":
				if n.Parent() == nil || n.Parent().Kind() != "template_declaration" || !invocationResult(cppRecord{u: v, node: n}) {
					return false
				}
			}
			arm := 3
			for p := n.Parent(); p != nil; p = p.Parent() {
				if p.Kind() != "preproc_if" && p.Kind() != "preproc_ifdef" || headerGuard(p, v.src) {
					continue
				}
				alt := p.ChildByFieldName("alternative")
				if arm != 3 || alt == nil || alt.Kind() != "preproc_else" || group != 0 && p.Id() != group {
					return false
				}
				group = p.Id()
				arm = 1
				if n.StartByte() >= alt.StartByte() {
					arm = 2
				}
			}
			if arms&arm != 0 {
				return false
			}
			source, arms = v, arms|arm
		}
	}
	return arms == 3
}

func invocationResult(trait cppRecord) bool {
	params := trait.node.Parent().ChildByFieldName("parameters")
	if params == nil || params.NamedChildCount() != 2 || params.NamedChild(0).Kind() != "type_parameter_declaration" || params.NamedChild(1).Kind() != "variadic_type_parameter_declaration" {
		return false
	}
	x := trait.u.text(params.NamedChild(0).NamedChild(0))
	y := trait.u.text(params.NamedChild(1).NamedChild(0))
	expr := strings.Join(strings.Fields(trait.u.text(trait.node.ChildByFieldName("type"))), "")
	expr, ok := strings.CutPrefix(expr, "decltype(")
	if !ok {
		return false
	}
	expr, ok = strings.CutSuffix(expr, "(std::declval<"+x+">(),std::declval<"+y+">()...))")
	if !ok {
		return false
	}
	wrapper, member, ok := strings.Cut(expr, "<"+x+","+y+"...>::")
	if !ok || !macroIdentifier(wrapper) {
		return false
	}
	owner, method, ok := strings.Cut(member, "::")
	return ok && macroIdentifier(owner) && macroIdentifier(method)
}
