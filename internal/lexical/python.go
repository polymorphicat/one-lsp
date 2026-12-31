package lexical

import (
	"strings"

	ts "github.com/tree-sitter/go-tree-sitter"
)

func (b *builder) python(n *ts.Node, s *scope) {
	if n == nil {
		return
	}
	switch n.Kind() {
	case "import_from_statement", "import_statement":
		module := n.ChildByFieldName("module_name")
		spec := b.text(module)
		if module != nil {
			b.module(module, spec)
		}
		for i := uint(0); i < n.NamedChildCount(); i++ {
			c := n.NamedChild(i)
			if module != nil && c.Id() == module.Id() || (c.Kind() != "aliased_import" && c.Kind() != "dotted_name") {
				continue
			}
			id, original := named(c)
			if id == nil {
				continue
			}
			name := b.text(id)
			if original != nil {
				name = b.text(original)
			}
			target := binding{module: spec, name: name}
			if module == nil || strings.Trim(spec, ".") == "" {
				target = binding{module: spec + name, name: "*"}
				b.module(nil, target.module)
			} else {
				// A from-import may denote a child module in a namespace package.
				b.module(nil, spec+"."+name)
			}
			b.alias(s, id, original, target)
			if s == b.top && strings.HasPrefix(spec, ".") && target.name != "*" {
				b.exports[b.text(id)] = target
			}
		}
		return
	case "function_definition", "class_definition":
		b.pythonSignature(n, s)
		name := n.ChildByFieldName("name")
		kind := 12
		if n.Kind() == "class_definition" {
			kind = 5
		}
		exp := ""
		if s == b.top {
			exp = b.text(name)
		}
		b.define(name, s, kind, exp)
		if name != nil {
			if kind == 5 {
				b.pythonClass(n, name, s)
			} else if s == b.top && n.ChildByFieldName("return_type") != nil {
				b.py.returns[b.span(name)] = b.pyType(n.ChildByFieldName("return_type"), s)
			}
		}
		// A completion only needs the lexical scopes enclosing its cursor.
		// Class members and function return types were collected above.
		if b.pyCursor != nil {
			span := b.span(n)
			if !span.Contains(*b.pyCursor) && span.End != *b.pyCursor {
				return
			}
		}
		inner := &scope{parent: s}
		b.python(n.ChildByFieldName("parameters"), inner)
		b.python(n.ChildByFieldName("superclasses"), s)
		b.python(n.ChildByFieldName("return_type"), s)
		previous := b.pyReturn
		b.pyReturn = pyHint{}
		if b.pyCursor == nil && n.Parent().Kind() != "decorated_definition" {
			b.pyReturn = b.pyHint(n.ChildByFieldName("return_type"), s)
		}
		b.python(n.ChildByFieldName("body"), inner)
		b.pyReturn = previous
		return
	case "parameters":
		for i := uint(0); i < n.NamedChildCount(); i++ {
			c := n.NamedChild(i)
			id := c.ChildByFieldName("name")
			if id == nil {
				id = c
				if id.Kind() != "identifier" {
					id = c.NamedChild(0)
				}
			}
			if id != nil && id.Kind() == "identifier" {
				b.define(id, s, 13, "")
				b.pythonLocal(id, c.ChildByFieldName("type"), nil, s.parent)
			}
			b.python(c.ChildByFieldName("type"), s.parent)
			b.python(c.ChildByFieldName("value"), s.parent)
		}
		return
	case "return_statement":
		if !n.HasError() {
			b.pyCheckLiteral(b.pyReturn, n.NamedChild(0), true)
		}
	case "assignment":
		id := n.ChildByFieldName("left")
		if id != nil && id.Kind() == "identifier" {
			if b.pyCursor == nil && !n.HasError() {
				b.pyCheckLiteral(b.pyHint(n.ChildByFieldName("type"), s), n.ChildByFieldName("right"), false)
			}
			exp := ""
			if s == b.top {
				exp = b.text(id)
			}
			// Assignment can replace a previously imported alias with a local.
			if previous, ok := s.names[b.text(id)]; !ok || previous.module != "" {
				b.define(id, s, 13, exp)
				typ, rhs := n.ChildByFieldName("type"), n.ChildByFieldName("right")
				b.pythonLocal(id, typ, rhs, s)
				if b.pyCursor != nil && typ == nil {
					b.pyPathAt(id, rhs, s)
				}
			} else {
				// A reassignment may change the receiver. Do not keep the
				// original inferred type for later member requests.
				delete(b.py.locals, previous.span)
				delete(b.pyPaths, previous.span)
				b.use(id, s, b.text(id), "")
			}
			b.python(n.ChildByFieldName("right"), s)
			b.python(n.ChildByFieldName("type"), s)
			return
		}
	case "call":
		b.pythonCall(n)
	case "if_statement":
		b.pythonGuard(n, s)
	case "attribute":
		obj, prop := n.ChildByFieldName("object"), n.ChildByFieldName("attribute")
		b.python(obj, s)
		if b.pyCursor != nil && obj != nil && obj.Kind() != "identifier" {
			b.pyPathAt(prop, obj, s)
		}
		b.use(prop, s, b.text(obj), b.text(prop))
		return
	case "identifier":
		b.use(n, s, b.text(n), "")
		return
	case "keyword_argument":
		b.python(n.ChildByFieldName("value"), s)
		return
	}
	for i := uint(0); i < n.NamedChildCount(); i++ {
		b.python(n.NamedChild(i), s)
	}
}
