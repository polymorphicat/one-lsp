package lexical

import (
	"strings"

	ts "github.com/tree-sitter/go-tree-sitter"
)

func (b *builder) csUsing(n *ts.Node, s *scope) {
	if n.NamedChildCount() == 0 {
		return
	}
	path := n.NamedChild(n.NamedChildCount() - 1)
	name := b.text(path)
	if alias := n.ChildByFieldName("name"); alias != nil {
		original := path
		if path.Kind() == "qualified_name" {
			original = path.ChildByFieldName("name")
		}
		if _, duplicate := s.names[b.text(alias)]; duplicate {
			s.put(b.text(alias), binding{module: ambiguous})
			return
		}
		b.alias(s, alias, original, binding{module: qualified, name: name})
		return
	}
	for i := uint(0); i < n.ChildCount(); i++ {
		if n.Child(i).Kind() == "static" {
			b.cs.statics = append(b.cs.statics, name)
			break
		}
	}
	b.spaces = append(b.spaces, name+".")
}

func (b *builder) csAttributes(n *ts.Node, s *scope, prefix string) {
	for i := uint(0); i < n.NamedChildCount(); i++ {
		attr := n.NamedChild(i)
		for j := uint(0); j < attr.NamedChildCount(); j++ {
			if args := attr.NamedChild(j); args.Kind() == "attribute_argument_list" {
				b.namespaced(args, s, prefix)
			}
		}
	}
}

func (b *builder) csDeclaration(n, id *ts.Node, s, inner *scope, prefix string, kind int) {
	name := b.text(id)
	// A constructor cannot replace the class in type lookup.
	declScope := s
	if n.Kind() == "constructor_declaration" {
		declScope = inner
	}
	b.define(id, declScope, kind, prefix+name)
	b.csTypeParameters(n, inner)
	if id != nil {
		switch n.Kind() {
		case "method_declaration":
			b.csDeclareMethod(n, id, prefix, inner)
			s.put(name, binding{module: qualified, name: strings.TrimSuffix(prefix, ".") + "\x00." + name})
		case "property_declaration":
			b.csDeclareValue(n, id, n.ChildByFieldName("type"), prefix, s, 10)
		}
	}
	for i := uint(0); i < n.NamedChildCount(); i++ {
		c := n.NamedChild(i)
		switch c.Kind() {
		case "modifier":
			if b.text(c) == "static" {
				inner.put(csStaticContext, binding{})
			}
		case "attribute_list":
			b.csAttributes(c, s, prefix)
		case "constructor_initializer", "explicit_interface_specifier":
			b.namespaced(c, inner, prefix)
		}
	}
	for _, field := range []string{"returns", "type", "value", "accessors"} {
		b.namespaced(n.ChildByFieldName(field), inner, prefix)
	}
}

func (b *builder) csVariable(n, id *ts.Node, s *scope, prefix string) *scope {
	if n.Kind() == "variable_declarator" {
		decl := n.Parent().Parent()
		if decl != nil && decl.Kind() == "field_declaration" {
			b.define(id, s, 8, prefix+b.text(id))
			b.csLocal(n, id, s, prefix)
			b.csDeclareValue(decl, id, n.Parent().ChildByFieldName("type"), prefix, s, 5)
			// Field initializers cannot use an implicit instance receiver.
			inner := &scope{parent: s}
			inner.put(csStaticContext, binding{})
			return inner
		}
	}
	b.define(id, s, 13, "")
	b.csLocal(n, id, s, prefix)
	return s
}
