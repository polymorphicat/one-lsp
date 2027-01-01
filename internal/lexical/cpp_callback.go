package lexical

import (
	"slices"
	"strings"

	ts "github.com/tree-sitter/go-tree-sitter"
)

// Only accept a partial specialization whose pattern is exactly
// R (*)(Args...) or R(Args...), using both template parameters.
// More specific signatures, noexcept and constraints require matching.
func (u *cppUnit) callbackSpecialization(decl *ts.Node) cppRecordShape {
	outer := decl.Parent()
	if outer == nil || outer.Kind() != "template_declaration" || cppChildKind(outer, "requires_clause") || decl.ChildByFieldName("body") == nil {
		return cppAnyRecord
	}
	params := outer.ChildByFieldName("parameters")
	if params == nil || params.HasError() || params.NamedChildCount() != 2 {
		return cppAnyRecord
	}
	result, pack := params.NamedChild(0), params.NamedChild(1)
	if result.Kind() != "type_parameter_declaration" || pack.Kind() != "variadic_type_parameter_declaration" {
		return cppAnyRecord
	}
	ret, args := u.text(result.NamedChild(0)), u.text(pack.NamedChild(0))
	_, arg := cppOneType(u, decl.ChildByFieldName("name"))
	if ret != "" && args != "" && arg != nil {
		switch strings.Join(strings.Fields(u.text(arg)), "") {
		case ret + "(*)(" + args + "...)":
			return cppFunctionPointerArgument
		case ret + "(" + args + "...)":
			return cppFunctionArgument
		case ret + "(" + args + "...)const":
			return cppConstFunctionArgument
		}
	}
	return cppAnyRecord
}

func (q *cppMemberLookup) callbackInstance(receiver *ts.Node, name string) cppRecord {
	u := q.units[0]
	decl, _ := u.receiverDeclaration(receiver)
	if decl == nil || decl.HasError() || unknownNativeCondition(decl, u.src, nil) {
		return cppRecord{}
	}
	_, arg := cppOneType(u, decl.ChildByFieldName("type"))
	if arg == nil || !q.callbackType(u, arg) {
		return cppRecord{}
	}
	c := q.recordFor(name, cppFunctionPointerArgument)
	if c.node == nil {
		return cppRecord{}
	}
	if c.u == u {
		if c.node.StartByte() >= decl.StartByte() {
			return cppRecord{}
		}
	} else if !slices.Contains(q.walkHeaders(u.file, u.visibleImports(u.span(decl).Start), true), c.u.file) {
		return cppRecord{}
	}
	return c
}

func (q *cppMemberLookup) callbackType(u *cppUnit, desc *ts.Node) bool {
	for range 4 {
		if desc == nil || desc.HasError() {
			return false
		}
		if d := desc.ChildByFieldName("declarator"); d != nil {
			if d.Kind() != "abstract_function_declarator" || d.NamedChildCount() != 2 {
				return false
			}
			ptr, params := d.ChildByFieldName("declarator"), d.ChildByFieldName("parameters")
			return ptr != nil && params != nil && !cppChildKind(params, "...") && strings.Join(strings.Fields(u.text(ptr)), "") == "(*)"
		}
		if desc.NamedChildCount() != 1 {
			return false
		}
		typ := desc.ChildByFieldName("type")
		if typ == nil {
			return false
		}
		if name, arg := cppOneType(u, typ); arg != nil {
			if !q.identityTemplate(u, typ, name) {
				return false
			}
			desc = arg
			continue
		}
		alias := q.typeDeclaration(u, typ, u.text(typ))
		if alias.node == nil || alias.node.Kind() != "alias_declaration" || alias.node.HasError() || alias.node.Parent() == nil || alias.node.Parent().Kind() == "template_declaration" {
			return false
		}
		u, desc = alias.u, alias.node.ChildByFieldName("type")
	}
	return false
}
