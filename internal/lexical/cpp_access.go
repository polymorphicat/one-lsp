package lexical

import (
	"slices"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	ts "github.com/tree-sitter/go-tree-sitter"
)

// The implicit object is available only in an actual member function.
// In particular, an unknown qualifier or mismatched out-of-line signature
// must not grant private access.
type cppEnclosing struct {
	name             string
	constant, static bool
}

func (q *cppMemberLookup) enclosingMethod() cppEnclosing {
	if q.enclosing != nil {
		return *q.enclosing
	}
	q.enclosing = &cppEnclosing{}
	for p := q.site.Parent(); p != nil; p = p.Parent() {
		switch p.Kind() {
		case "lambda_expression", "class_specifier", "struct_specifier":
			return cppEnclosing{}
		case "function_definition":
			*q.enclosing = q.methodContext(p)
			return *q.enclosing
		}
	}
	return cppEnclosing{}
}

func (q *cppMemberLookup) methodContext(fn *ts.Node) cppEnclosing {
	u := q.units[0]
	id, params := declarator(fn.ChildByFieldName("declarator"))
	if id == nil || params == nil || params.HasError() || unknownNativeCondition(id, u.src, nil) {
		return cppEnclosing{}
	}
	e := cppEnclosing{constant: u.qualifier(params.Parent(), "const")}
	if body := fn.Parent(); body != nil && body.Kind() == "field_declaration_list" {
		e.name = strings.TrimSuffix(u.enclosingScope(fn, true), "::")
		e.static = u.storageClass(fn, "static")
		return e
	}
	qual := nativeQualifiedName(id)
	if qual.Id() == id.Id() || qual.HasError() {
		return cppEnclosing{}
	}
	prefix, ok := strings.CutSuffix(u.text(qual), "::"+u.text(id))
	if !ok {
		return cppEnclosing{}
	}
	if before, _, templated := strings.Cut(prefix, "<"); templated {
		if !strings.HasSuffix(prefix, ">") || fn.Parent().Kind() != "template_declaration" {
			return cppEnclosing{}
		}
		prefix = before
	}
	e.name = u.enclosingNamespace(fn) + prefix
	rec := q.visibleRecord(e.name, id.StartByte())
	if rec.node == nil {
		return cppEnclosing{}
	}
	count := 0
	rec.fields(false, true, func(name, d, decl *ts.Node, kind int) {
		if kind != 2 || u.text(id) != rec.u.text(name) {
			return
		}
		_, args := declarator(d)
		if args == nil || args.HasError() || args.NamedChildCount() != params.NamedChildCount() || e.constant != rec.u.qualifier(args.Parent(), "const") {
			return
		}
		for i := uint(0); i < args.NamedChildCount(); i++ {
			actual := u.prototypeParameter(params.NamedChild(i))
			if actual == "" || actual != rec.u.prototypeParameter(args.NamedChild(i)) {
				return
			}
		}
		e.static = rec.u.storageClass(decl, "static")
		count++
	})
	if count != 1 {
		return cppEnclosing{}
	}
	return e
}

func (c cppRecord) admits(owner string) bool {
	if owner == "" {
		return false
	}
	if owner == c.ns+c.u.text(c.node.ChildByFieldName("name")) {
		return true
	}
	body := c.node.ChildByFieldName("body")
	for i := uint(0); i < body.NamedChildCount(); i++ {
		n := body.NamedChild(i)
		if n.Kind() != "friend_declaration" || n.HasError() {
			continue
		}
		fields := strings.Fields(strings.TrimSuffix(c.u.text(n), ";"))
		if len(fields) == 3 && (fields[1] == "class" || fields[1] == "struct") && c.ns+fields[2] == owner {
			return true
		}
	}
	return false
}

type cppMember struct {
	owner       cppRecord
	id, d, decl *ts.Node
	kind        int
}

func (q *cppMemberLookup) memberLocation(m cppMember) protocol.Location {
	if m.id == nil {
		return protocol.Location{}
	}
	loc := protocol.Location{URI: m.owner.u.uri, Range: m.owner.u.span(m.id)}
	if m.kind == 2 && m.decl.Kind() != "function_definition" {
		return q.memberBody(m.owner.u, m.id, loc)
	}
	return loc
}

// Count hidden and unsupported candidates before narrowing by arity.
// A private or deleted overload can win overload resolution, and an
// unknown conversion cannot disambiguate two viable overloads.
func (q *cppMemberLookup) chooseMember(c cppRecord, a cppAccess) (cppMember, bool) {
	if _, unknown := slices.BinarySearch(c.u.pending, a.name); unknown {
		return cppMember{}, true
	}
	var viable []cppMember
	seen := 0
	gather := func(id, d, decl *ts.Node, kind int) {
		if c.u.text(id) != a.name || (kind == 2) != (a.args != nil) || decl.HasError() {
			return
		}
		if kind == 2 && !c.accepts(d, decl, a) {
			_, params := declarator(d)
			if params != nil && !params.HasError() && !cppChildKind(params, "...") && !cppChildKind(params, "variadic_parameter_declaration") && !cppChildKind(params, "optional_parameter_declaration") && params.NamedChildCount() != a.args.NamedChildCount() {
				seen++
			}
			return
		}
		seen++
		viable = append(viable, cppMember{c, id, d, decl, kind})
	}
	total := c.publicFields(a.constant, gather)[a.name]
	if total == 0 {
		return cppMember{}, false
	}
	if seen != total && c.admits(q.enclosingMethod().name) {
		seen = 0
		viable = nil
		c.fields(a.constant, true, gather)
	}
	if seen != total || len(viable) == 0 || len(viable) > 16 {
		return cppMember{}, true
	}
	if len(viable) == 1 {
		return viable[0], true
	}
	var hit cppMember
	if a.args == nil {
		return cppMember{}, true
	}
	for _, m := range viable {
		if !q.exactArguments(m, a.args) {
			continue
		}
		if hit.id != nil {
			return cppMember{}, true
		}
		hit = m
	}
	return hit, true
}

func (q *cppMemberLookup) exactArguments(m cppMember, args *ts.Node) bool {
	_, params := declarator(m.d)
	if params == nil || params.NamedChildCount() != args.NamedChildCount() {
		return false
	}
	for j := uint(0); j < args.NamedChildCount(); j++ {
		expected := m.owner.u.prototypeParameter(params.NamedChild(j))
		actual := q.argumentType(args.NamedChild(j), 0)
		if actual == "" || actual != expected {
			return false
		}
	}
	return true
}

func (q *cppMemberLookup) argumentType(n *ts.Node, depth int) string {
	if n == nil || depth > 5 {
		return ""
	}
	u := q.units[0]
	switch n.Kind() {
	case "number_literal", "char_literal", "true", "false":
		return (cppScope{local: u}).expressionType(n, 0)
	case "identifier":
		decl, d := u.receiverDeclaration(n)
		if decl != nil && !u.qualifier(decl, "volatile") {
			return cppDeclaredType(u, decl, d)
		}
	case "binary_expression":
		op := u.text(n.ChildByFieldName("operator"))
		if op != "+" && op != "-" && op != "*" {
			return ""
		}
		lhs := q.argumentType(n.ChildByFieldName("left"), depth+1)
		if lhs == "int" && q.argumentType(n.ChildByFieldName("right"), depth+1) == lhs {
			return lhs
		}
	}
	return ""
}
