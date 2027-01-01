package lexical

import (
	"strings"

	ts "github.com/tree-sitter/go-tree-sitter"
)

func (q *cppMemberLookup) findAccess(record string, a cppAccess, off uint) (cppMember, bool) {
	c := q.visibleRecord(record, off)
	if c.node == nil && a.receiver != nil && a.receiver.Kind() == "identifier" {
		c = q.callbackInstance(a.receiver, record)
	}
	if c.node == nil {
		return cppMember{}, false
	}
	return q.inheritedMember(c, record, a, off, 0)
}

// A derived declaration hides all the base candidates. Otherwise each
// public inheritance path must be known, and at most one may contribute
// the name, even if another overload looks less callable.
func (q *cppMemberLookup) inheritedMember(c cppRecord, receiver string, a cppAccess, off uint, depth int) (cppMember, bool) {
	q.budget--
	if depth >= 8 || q.budget < 0 {
		return cppMember{}, true
	}
	access := cppPublic
	if depth > 0 && q.enclosingMethod().name == receiver {
		access = cppProtected
	}
	if hit, shadow := q.chooseMember(c, a, access); shadow {
		return hit, true
	}
	bases, ok := c.baseNames(a.name)
	if !ok {
		return cppMember{}, true
	}
	var hit cppMember
	for _, name := range bases {
		base := q.visibleRecord(name, off)
		// An unavailable base cannot establish a member. A bare call
		// retains a known namespace binding only when no visible
		// declaration, conditional or malformed, can hide it.
		if base.node == nil && depth == 0 && len(bases) == 1 && len(q.free) == 1 && !q.mayHideFunction(a.name, q.free[0]) {
			return cppMember{}, false
		}
		if base.node == nil || !q.baseVisible(c, base) {
			return cppMember{}, true
		}
		next, shadow := q.inheritedMember(base, receiver, a, off, depth+1)
		if !shadow {
			continue
		}
		if next.id == nil || hit.id != nil {
			return cppMember{}, true
		}
		hit = next
	}
	return hit, hit.id != nil
}

func (q *cppMemberLookup) baseVisible(c, base cppRecord) bool {
	if c.u == base.u {
		return base.node.StartByte() < c.node.StartByte()
	}
	count := c.u.visibleImports(c.u.span(c.node).Start)
	for _, h := range q.walkHeaders(c.u.file, count, true) {
		if h == base.u.file {
			return true
		}
	}
	return false
}

func (c cppRecord) singleTypeTemplate() bool {
	t := c.node.Parent()
	if t == nil || t.Kind() != "template_declaration" || cppChildKind(t, "requires_clause") {
		return false
	}
	params := t.ChildByFieldName("parameters")
	if params == nil || params.HasError() || params.NamedChildCount() != 1 {
		return false
	}
	switch params.NamedChild(0).Kind() {
	case "type_parameter_declaration", "variadic_type_parameter_declaration":
		return true
	}
	return false
}

func (c cppRecord) baseNames(member string) ([]string, bool) {
	var clause *ts.Node
	for i := uint(0); i < c.node.NamedChildCount(); i++ {
		n := c.node.NamedChild(i)
		if n.Kind() == "base_class_clause" {
			clause = n
			break
		}
	}
	if clause == nil {
		return nil, true
	}
	body := c.node.ChildByFieldName("body")
	if clause.HasError() || body == nil || cppChildKind(body, "preproc_if") || cppChildKind(body, "preproc_ifdef") {
		return nil, false
	}
	for i := uint(0); i < body.NamedChildCount(); i++ {
		n := body.NamedChild(i)
		if n.Kind() == "using_declaration" && (n.HasError() || strings.Contains(c.u.text(n), member)) {
			return nil, false
		}
	}
	var names []string
	visible := c.node.Kind() == "struct_specifier"
	for i := uint(0); i < clause.NamedChildCount(); i++ {
		part := clause.NamedChild(i)
		switch part.Kind() {
		case "access_specifier":
			visible = c.u.text(part) == "public"
		case "comment":
			continue
		case "type_identifier", "qualified_identifier", "template_type":
			if !visible || len(names) >= 4 {
				return nil, false
			}
			raw := c.u.text(part)
			// In a dependent base like "class D : T", T is not a
			// similarly spelled class in the enclosing namespace.
			if parent := c.node.Parent(); parent != nil && parent.Kind() == "template_declaration" {
				if params := parent.ChildByFieldName("parameters"); params != nil {
					for j := uint(0); j < params.NamedChildCount(); j++ {
						p := params.NamedChild(j)
						if p.Kind() != "type_parameter_declaration" || c.u.text(p.NamedChild(0)) == raw {
							return nil, false
						}
					}
				}
			}
			leaf := part
			for leaf != nil && leaf.Kind() == "qualified_identifier" {
				leaf = leaf.ChildByFieldName("name")
			}
			if leaf == nil {
				return nil, false
			}
			if leaf.Kind() == "template_type" {
				args := leaf.ChildByFieldName("arguments")
				if args == nil || args.NamedChildCount() != 1 || args.NamedChild(0).Kind() != "type_descriptor" {
					return nil, false
				}
			} else if leaf.Kind() != "type_identifier" {
				return nil, false
			}
			if strings.HasPrefix(raw, "::") {
				raw = raw[2:]
			} else {
				raw = c.ns + raw
			}
			names = append(names, raw)
			visible = c.node.Kind() == "struct_specifier"
		default:
			return nil, false
		}
	}
	return names, len(names) > 0
}
