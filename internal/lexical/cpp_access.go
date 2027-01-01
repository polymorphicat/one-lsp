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
	invalid          bool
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
	if id == nil {
		id = cppDestructor(params)
	}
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
	if id.Kind() == "destructor_name" {
		if rec.declaresDestructor(u.text(id)) {
			return e
		}
		return cppEnclosing{invalid: true}
	}
	count := 0
	rec.fields(false, cppPrivate, func(name, d, decl *ts.Node, kind int) {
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
		return cppEnclosing{invalid: true}
	}
	return e
}

func (c cppRecord) declaresDestructor(name string) bool {
	if name != "~"+c.u.text(c.node.ChildByFieldName("name")) {
		return false
	}
	body := c.node.ChildByFieldName("body")
	for i := uint(0); i < body.NamedChildCount(); i++ {
		decl := body.NamedChild(i)
		if decl.Kind() != "declaration" || decl.HasError() || cppChildKind(decl, "delete_method_clause") {
			continue
		}
		_, params := declarator(decl.ChildByFieldName("declarator"))
		if id := cppDestructor(params); id != nil && c.u.text(id) == name {
			return true
		}
	}
	return false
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
func (q *cppMemberLookup) chooseMember(c cppRecord, a cppAccess, access cppAccessLevel) (cppMember, bool) {
	if c.conditionalMember(a.name) {
		return cppMember{}, true
	}
	var viable []cppMember
	seen := 0
	gather := func(id, d, decl *ts.Node, kind int) {
		if c.u.text(id) != a.name || (kind == 2) != (a.args != nil) || decl.HasError() {
			return
		}
		if kind == 2 {
			_, params := declarator(d)
			if params == nil || params.HasError() {
				return
			}
			if a.lvalue && c.u.rvalueOnly(params.Parent()) {
				seen++
				return
			}
			if a.constant && !c.u.qualifier(params.Parent(), "const") && !c.u.storageClass(decl, "static") || excludedArity(params, a.args) {
				seen++
				return
			}
			if !c.accepts(d, decl, a) {
				return
			}
		}
		seen++
		viable = append(viable, cppMember{c, id, d, decl, kind})
	}
	total := c.fields(false, access, gather)[a.name]
	if total == 0 {
		return cppMember{}, false
	}
	if seen != total && c.admits(q.enclosingMethod().name) {
		seen = 0
		viable = nil
		c.fields(false, cppPrivate, gather)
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
	best, tie := 2, false
	for _, m := range viable {
		_, params := declarator(m.d)
		if !q.exactArguments(c.u, params, a.args, 0) {
			continue
		}
		rank := 0
		if c.u.qualifier(params.Parent(), "const") {
			rank++
		}
		switch {
		case rank < best:
			best, hit, tie = rank, m, false
		case rank == best:
			tie = true
		}
	}
	if tie {
		return cppMember{}, true
	}
	return hit, true
}

func (u *cppUnit) rvalueOnly(d *ts.Node) bool {
	for i := uint(0); i < d.NamedChildCount(); i++ {
		if n := d.NamedChild(i); n.Kind() == "ref_qualifier" && u.text(n) == "&&" {
			return true
		}
	}
	return false
}

func (c cppRecord) conditionalMember(name string) bool {
	if _, unknown := slices.BinarySearch(c.u.pending, name); !unknown {
		return false
	}
	body := c.node.ChildByFieldName("body")
	for i := uint(0); i < body.NamedChildCount(); i++ {
		n := body.NamedChild(i)
		if n.Kind() != "preproc_if" && n.Kind() != "preproc_ifdef" {
			continue
		}
		if n.HasError() {
			return true
		}
		// A type use in a data member (e.g. Node *next) does not declare
		// another Node constructor.
		for j := uint(0); j < n.NamedChildCount(); j++ {
			child := n.NamedChild(j)
			switch child.Kind() {
			case "comment":
				continue
			case "field_declaration", "declaration", "function_definition":
				if c.declares(child, name) {
					return true
				}
			default:
				if strings.Contains(c.u.text(child), name) {
					return true
				}
			}
		}
	}
	return false
}

func (c cppRecord) declares(decl *ts.Node, name string) bool {
	for i := uint(0); i < decl.ChildCount(); i++ {
		if decl.FieldNameForChild(uint32(i)) != "declarator" {
			continue
		}
		id, _ := declarator(decl.Child(i))
		if id != nil && c.u.text(id) == name {
			return true
		}
	}
	return false
}

func excludedArity(params, args *ts.Node) bool {
	if params.NamedChildCount() == args.NamedChildCount() {
		return false
	}
	for _, kind := range []string{"...", "variadic_parameter_declaration", "optional_parameter_declaration", "comment"} {
		if cppChildKind(params, kind) {
			return false
		}
	}
	return true
}

func (q *cppMemberLookup) exactArguments(u *cppUnit, params, args *ts.Node, depth int) bool {
	if params == nil || params.NamedChildCount() != args.NamedChildCount() {
		return false
	}
	for j := uint(0); j < args.NamedChildCount(); j++ {
		expected := u.prototypeParameter(params.NamedChild(j))
		actual := q.argumentType(args.NamedChild(j), depth)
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
	case "call_expression":
		return q.localCallResult(n, depth+1)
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

// A helper in this source file may provide an argument to an overload.
// Require one preceding definition in the current or its unnamed namespace
// and an exact match for every argument. Do not infer from a result name.
func (q *cppMemberLookup) localCallResult(n *ts.Node, depth int) string {
	u := q.units[0]
	fn, args := n.ChildByFieldName("function"), n.ChildByFieldName("arguments")
	if fn == nil || fn.Kind() != "identifier" || args == nil || args.HasError() || args.NamedChildCount() > 16 {
		return ""
	}
	name, ns := u.text(fn), u.enclosingNamespace(n)
	for _, h := range q.headers[1:] {
		if _, ok := h.exports[ns+name]; ok {
			return ""
		}
	}
	var result string
	for _, sym := range u.outline {
		if sym.name != ns+name && sym.name != ns+"::"+name {
			continue
		}
		q.budget--
		if sym.kind != 12 || q.budget < 0 {
			return ""
		}
		off, ok := protocol.Offset(string(u.src), sym.span.Start)
		if !ok || off >= int(n.StartByte()) {
			continue
		}
		id := u.tree.RootNode().NamedDescendantForByteRange(uint(off), uint(off+1))
		if id == nil || id.Parent() == nil || id.Parent().Kind() != "function_declarator" || unknownNativeCondition(id, u.src, nil) {
			return ""
		}
		d := id.Parent()
		decl := d.Parent()
		for decl != nil && (decl.Kind() == "pointer_declarator" || decl.Kind() == "reference_declarator") {
			decl = decl.Parent()
		}
		if decl == nil || decl.Kind() != "function_definition" || decl.Parent() == nil || decl.Parent().Kind() == "template_declaration" || d.HasError() {
			return ""
		}
		params := d.ChildByFieldName("parameters")
		if !q.exactArguments(u, params, args, depth) {
			continue
		}
		if result != "" {
			return ""
		}
		result = cppDeclaredType(u, decl, decl.ChildByFieldName("declarator"))
	}
	return result
}
