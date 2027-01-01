package lexical

import (
	"strings"

	ts "github.com/tree-sitter/go-tree-sitter"
)

// Resolve each link from left to right. A private field, unknown receiver,
// ambiguous call, or invalid pointer operator stops the chain immediately.
func (q *cppMemberLookup) objectType(u *cppUnit, n *ts.Node, depth int) string {
	if n == nil || n.HasError() || depth > 6 {
		return ""
	}
	switch n.Kind() {
	case "this":
		env := q.enclosingMethod()
		if env.static || env.name == "" {
			return ""
		}
		if env.constant {
			return "const " + env.name + "*"
		}
		return env.name + "*"
	case "identifier":
		if typ := q.receiverVariable(u, n, false); typ != "" {
			if typ == "auto*" || typ == "const auto*" {
				return u.castPointer(n)
			}
			return q.boundRecordName(u, n, typ)
		}
		r, ok := u.refAt(u.span(n).Start)
		if !ok {
			return ""
		}
		if r.target.module == included {
			if typ := u.rangeType(n); typ != "" {
				return typ
			}
		}
		env := q.enclosingMethod()
		if env.name == "" || env.static {
			return ""
		}
		a := cppAccess{name: u.text(n), constant: env.constant}
		m := q.resolveAccess(env.name, a, n.StartByte())
		if r.target.module != included && (m.id == nil || m.owner.u != u || u.span(m.id) != r.target.span) {
			return ""
		}
		return q.resultType(m, env.constant)
	case "parenthesized_expression":
		return q.objectType(u, n.NamedChild(0), depth+1)
	case "call_expression", "field_expression":
		var a cppAccess
		if n.Kind() == "call_expression" {
			a.args = n.ChildByFieldName("arguments")
			n = n.ChildByFieldName("function")
			if n == nil || n.Kind() != "field_expression" || a.args == nil || a.args.NamedChildCount() > 64 {
				return ""
			}
		}
		field := n.ChildByFieldName("field")
		if field == nil || field.Kind() != "field_identifier" {
			return ""
		}
		a.name = u.text(field)
		base := q.objectType(u, n.ChildByFieldName("argument"), depth+1)
		typ := cppReceiver(base, u.text(n.ChildByFieldName("operator")))
		typ, a.constant = strings.CutPrefix(typ, "const ")
		if typ == "" || strings.Contains(typ, "<") {
			return ""
		}
		return q.resultType(q.resolveAccess(strings.TrimPrefix(typ, "::"), a, n.StartByte()), a.constant)
	}
	return ""
}

func (q *cppMemberLookup) resultType(m cppMember, constant bool) string {
	if m.id == nil {
		return ""
	}
	c := m.owner
	node := m.decl.ChildByFieldName("type")
	if node == nil || c.u.qualifier(m.decl, "volatile") {
		return ""
	}
	raw := c.u.text(node)
	typ := cppDeclaredType(c.u, m.decl, m.d)
	switch node.Kind() {
	case "type_identifier":
		name := c.ns + c.u.text(c.node.ChildByFieldName("name")) + "::" + raw
		if nested := q.record(name); nested.node != nil && nested.u == c.u {
			typ = name + strings.TrimPrefix(typ, raw)
		} else {
			ns := c.ns
			if ref, ok := c.u.refAt(c.u.span(node).Start); ok && ref.target.module == included {
				for ns == "::" || strings.HasSuffix(ns, "::::") {
					ns = strings.TrimSuffix(ns, "::")
				}
			}
			typ = ns + typ
		}
	case "qualified_identifier", "template_type":
		if m.kind == 5 && strings.Contains(typ, "<") && typ == raw {
			return q.smartPointer(c, node)
		}
	case "primitive_type", "sized_type_specifier":
	default:
		return ""
	}
	if c.u.qualifier(m.decl, "const") || constant && m.kind == 5 && !strings.HasSuffix(typ, "*") {
		return "const " + typ
	}
	return typ
}

// The declaration in a range-for is scoped to its body. It is not a
// parameter or a local declaration in the flat lexical index.
func (u *cppUnit) rangeType(n *ts.Node) string {
	for p := n.Parent(); p != nil; p = p.Parent() {
		switch p.Kind() {
		case "lambda_expression", "function_definition":
			return ""
		case "for_range_loop":
			d := p.ChildByFieldName("declarator")
			body := p.ChildByFieldName("body")
			id, _ := declarator(d)
			if id == nil || body == nil || body.StartByte() > n.StartByte() || u.text(id) != u.text(n) {
				continue
			}
			typ := u.receiverType(p, d)
			if typ == "" || typ == "auto" || u.qualifier(p, "volatile") {
				return ""
			}
			if u.qualifier(p, "const") {
				typ = "const " + typ
			}
			return typ
		}
	}
	return ""
}

// For "auto* p = static_cast<X*>(...)" the cast fixes the pointee
// independently of the initializer's value. Do not project auto through
// arbitrary factories, references, multiple indirections or volatile.
func (u *cppUnit) castPointer(n *ts.Node) string {
	decl, d := u.receiverDeclaration(n)
	if decl == nil || d == nil || d.Kind() != "init_declarator" || d.HasError() {
		return ""
	}
	init := d.ChildByFieldName("value")
	if init == nil || init.Kind() != "call_expression" {
		return ""
	}
	fn, args := init.ChildByFieldName("function"), init.ChildByFieldName("arguments")
	if fn == nil || fn.Kind() != "template_function" || u.text(fn.ChildByFieldName("name")) != "static_cast" || args == nil || args.NamedChildCount() != 1 {
		return ""
	}
	types := fn.ChildByFieldName("arguments")
	if types == nil || types.NamedChildCount() != 1 {
		return ""
	}
	desc := types.NamedChild(0)
	typ, ptr := desc.ChildByFieldName("type"), desc.ChildByFieldName("declarator")
	if typ == nil || ptr == nil || ptr.Kind() != "abstract_pointer_declarator" || ptr.NamedChildCount() != 0 || u.qualifier(desc, "volatile") {
		return ""
	}
	result := u.receiverType(desc, ptr)
	if u.qualifier(desc, "const") || u.qualifier(decl, "const") {
		result = "const " + result
	}
	return result
}
