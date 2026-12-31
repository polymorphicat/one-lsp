package lexical

import (
	"bytes"
	"strings"

	ts "github.com/tree-sitter/go-tree-sitter"
)

func cppDeclaredType(u *cppUnit, decl, d *ts.Node) string {
	t := u.text(decl.ChildByFieldName("type"))
	for ; d != nil; d = d.ChildByFieldName("declarator") {
		switch d.Kind() {
		case "pointer_declarator", "abstract_pointer_declarator":
			t += "*"
		case "function_declarator":
			for i := uint(0); i < d.NamedChildCount(); i++ {
				child := d.NamedChild(i)
				if child.Kind() == "trailing_return_type" && child.NamedChildCount() == 1 {
					desc := child.NamedChild(0)
					return cppDeclaredType(u, desc, desc.ChildByFieldName("declarator"))
				}
			}
		}
	}
	return t
}

type cppRecord struct {
	u    *cppUnit
	node *ts.Node
	ns   string
}

func (q *cppCompletion) namespace(u *cppUnit, n *ts.Node) string {
	var ns string
	for p := n.Parent(); p != nil; p = p.Parent() {
		if p.Kind() == "namespace_definition" {
			ns = u.text(p.ChildByFieldName("name")) + "::" + ns
		}
	}
	return q.namespaceAt(u.file, uint32(n.StartPosition().Row)) + ns
}

// Use spelling only to shortlist files. A match must be a real declaration
// in the requested namespace, never a forward declaration or a comment.
func (q *cppCompletion) record(name string) cppRecord {
	var found cppRecord
	leaf := name
	if sep := strings.LastIndex(name, "::"); sep >= 0 {
		leaf = name[sep+2:]
	}
	if leaf == "" || len(name) > 512 {
		return found
	}
	key := []byte(leaf)
	remaining := 4096
	for _, u := range q.units {
		if q.ctx != nil && q.ctx.Err() != nil {
			return cppRecord{}
		}
		for from := 0; from < len(u.src); {
			i := bytes.Index(u.src[from:], key)
			if i < 0 {
				break
			}
			start := from + i
			from = start + len(key)
			if start > 0 && !strings.ContainsRune(" \t\r\n", rune(u.src[start-1])) {
				continue
			}
			tail := bytes.TrimLeft(u.src[from:], " \t\r\n")
			if len(tail) == 0 || !strings.ContainsRune("{:=", rune(tail[0])) || bytes.HasPrefix(tail, []byte("::")) {
				continue
			}
			remaining--
			if remaining < 0 {
				return cppRecord{}
			}
			root := q.parse(u)
			if root == nil {
				return cppRecord{}
			}
			id := root.NamedDescendantForByteRange(uint(start), uint(from))
			if id == nil || id.Kind() != "type_identifier" || u.text(id) != leaf {
				continue
			}
			n := id.Parent()
			if n == nil {
				continue
			}
			switch n.Kind() {
			case "alias_declaration":
			case "class_specifier", "struct_specifier", "union_specifier":
				if n.ChildByFieldName("body") == nil {
					continue
				}
			default:
				continue
			}
			if id2 := n.ChildByFieldName("name"); id2 == nil || id2.Id() != id.Id() {
				continue
			}
			ns := q.namespace(u, n)
			if ns+leaf != name {
				continue
			}
			if found.node != nil {
				return cppRecord{}
			}
			found = cppRecord{u, n, ns}
		}
	}
	return found
}

func (q *cppCompletion) members(typ string, visit func(string, string, string, int)) {
	q.budget--
	if typ == "" || len(typ) > 512 || q.budget < 0 {
		return
	}
	name, args, _ := strings.Cut(strings.TrimPrefix(typ, "::"), "<")
	c := q.record(name)
	u, n := c.u, c.node
	if n == nil {
		return
	}
	args = strings.TrimSuffix(args, ">")
	var param cppFunction
	// Only substitute a single template argument. A multi-argument
	// receiver still has known members, but no inferred parameter type.
	if parent := n.Parent(); !strings.Contains(args, ",") && args != "" && parent != nil && parent.Kind() == "template_declaration" {
		params := parent.ChildByFieldName("parameters")
		if params != nil && params.NamedChildCount() > 0 && params.NamedChild(0).Kind() == "type_parameter_declaration" {
			param.parameter = u.text(params.NamedChild(0).NamedChild(0))
		}
	}
	qualify := func(t string) string {
		if t == "" || len(t) > 512 {
			return ""
		}
		if t == param.parameter {
			return args
		}
		if strings.HasPrefix(t, "::") || c.ns != "" && strings.HasPrefix(t, c.ns) {
			return param.substitute(t, args)
		}
		return c.ns + param.substitute(t, args)
	}
	if n.Kind() == "alias_declaration" {
		if t := n.ChildByFieldName("type"); t != nil {
			target := qualify(u.text(t.ChildByFieldName("type")))
			// A bare argument in an alias is resolved at its declaration.
			if head, a, ok := strings.Cut(target, "<"); ok && c.ns != "" && cppIdentifier.FindString(a)+">" == a {
				target = head + "<" + c.ns + a
			}
			q.members(target, visit)
		}
		return
	}
	c.publicBases(func(base string) { q.members(qualify(base), visit) })
	c.publicFields(func(name, result string, kind int) { visit(name, typ, qualify(result), kind) })
}

func (c cppRecord) publicBases(visit func(string)) {
	u, n := c.u, c.node
	for i := uint(0); i < n.NamedChildCount(); i++ {
		base := n.NamedChild(i)
		if base.Kind() != "base_class_clause" {
			continue
		}
		visible := n.Kind() == "struct_specifier"
		for j := uint(0); j < base.NamedChildCount(); j++ {
			part := base.NamedChild(j)
			switch part.Kind() {
			case "access_specifier":
				visible = u.text(part) == "public"
			case "type_identifier", "qualified_identifier", "template_type":
				if visible {
					visit(u.text(part))
				}
				visible = n.Kind() == "struct_specifier"
			}
		}
	}
}

func (c cppRecord) publicFields(visit func(string, string, int)) {
	u, n := c.u, c.node
	body := n.ChildByFieldName("body")
	public := n.Kind() != "class_specifier"
	for i := uint(0); i < body.NamedChildCount(); i++ {
		decl := body.NamedChild(i)
		if decl.Kind() == "access_specifier" {
			public = u.text(decl) == "public"
			continue
		}
		if !public {
			continue
		}
		if decl.Kind() == "template_declaration" && decl.NamedChildCount() > 0 {
			decl = decl.NamedChild(decl.NamedChildCount() - 1)
		}
		if decl.Kind() != "field_declaration" && decl.Kind() != "function_definition" && decl.Kind() != "declaration" {
			continue
		}
		for j := uint(0); j < decl.ChildCount(); j++ {
			if decl.FieldNameForChild(uint32(j)) != "declarator" {
				continue
			}
			d := decl.Child(j)
			id, params := declarator(d)
			if id == nil || id.EndByte()-id.StartByte() > 256 || id.Kind() == "operator_name" || u.text(id) == u.text(n.ChildByFieldName("name")) {
				continue
			}
			kind := 5
			if params != nil {
				kind = 2
			}
			visit(u.text(id), cppDeclaredType(u, decl, d), kind)
		}
	}
}
