package lexical

import (
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	"github.com/polymorphicat/one-lsp/internal/syntax"
	ts "github.com/tree-sitter/go-tree-sitter"
)

func (b *builder) rustMemberSymbols(root *ts.Node) {
	syntax.RustMembers(b.src, root, func(container string, id *ts.Node, kind int, arg *ts.Node) {
		if arg == nil {
			b.addMember(container, symbol{b.text(id), kind, b.span(id)})
			return
		}
		// The nested parse starts immediately after the opening brace.
		base, origin := arg.StartByte()+1, arg.StartPosition()
		point := func(p ts.Point, offset uint) protocol.Position {
			if p.Row == 0 {
				p.Column += origin.Column + 1
			}
			p.Row += origin.Row
			return b.point(p, base+offset)
		}
		span := protocol.Range{Start: point(id.StartPosition(), id.StartByte()), End: point(id.EndPosition(), id.EndByte())}
		b.addMember(container, symbol{id.Utf8Text(b.src[base:]), kind, span})
	})
}

func (b *builder) rustUse(n *ts.Node, s *scope, prefix string, publish bool) {
	if n == nil {
		return
	}
	switch n.Kind() {
	case "scoped_use_list":
		b.rustUse(n.ChildByFieldName("list"), s, prefix+b.text(n.ChildByFieldName("path"))+"::", publish)
		return
	case "use_list":
		for i := uint(0); i < n.NamedChildCount(); i++ {
			b.rustUse(n.NamedChild(i), s, prefix, publish)
		}
		return
	case "use_wildcard":
		return
	}
	id, orig := named(n)
	path := orig
	if path == nil {
		path = id
	}
	if path == nil {
		return
	}
	full := prefix + b.text(path)
	k := strings.LastIndex(full, "::")
	if k < 0 {
		return
	}
	spec, name := full[:k], full[k+2:]
	// A grouped import of self binds its parent module (possibly
	// renamed), not a symbol literally called "self" in that module.
	if name == "self" && prefix != "" {
		local := spec
		if split := strings.LastIndex(spec, "::"); split >= 0 {
			local = spec[split+2:]
		}
		if orig != nil {
			local = b.text(id)
		}
		target := binding{module: spec, name: "*"}
		s.put(local, target)
		b.module(path, spec)
		if orig != nil {
			b.reference(id, target)
		}
		if publish {
			b.exports[local] = target
		}
		return
	}
	if path.Kind() == "scoped_identifier" {
		orig = path.ChildByFieldName("name")
		if id == path {
			id, orig = orig, nil
		}
	}
	b.module(path.ChildByFieldName("path"), spec)
	target := binding{module: spec, name: name}
	b.alias(s, id, orig, target)
	if id != nil {
		macro := binding{module: spec, name: macroKey + name}
		s.put(macroKey+b.text(id), macro)
		if publish {
			b.exports[macroKey+b.text(id)] = macro
		}
	}
	if publish && id != nil {
		b.exports[b.text(id)] = target
	}
}

func (b *builder) rust(n *ts.Node, s *scope) {
	if n == nil {
		return
	}
	if b.rustMacro(n, s) {
		return
	}
	switch n.Kind() {
	case "call_expression":
		id, args := n.ChildByFieldName("function"), n.ChildByFieldName("arguments")
		if id != nil && args != nil && id.Kind() == "identifier" {
			b.calls = append(b.calls, rustCall{id, args, s})
		}
	case "mod_item":
		id := n.ChildByFieldName("name")
		body := n.ChildByFieldName("body")
		if s == b.top && id != nil {
			// A use path can name a file without declaring it as a module.
			// Keep the declaration evidence in the file-local namespace.
			key := rustModKey + b.text(id)
			_, duplicate := b.exports[key]
			if duplicate || body != nil || n.HasError() || b.attribute(n, "path") != nil ||
				b.attribute(n, "cfg") != nil || b.attribute(n, "cfg_attr") != nil {
				b.exports[key] = binding{module: ambiguous}
			} else {
				b.exports[key] = binding{span: b.span(id)}
			}
		}
		if body != nil {
			b.rust(body, &scope{parent: s})
			return
		}
		spec := b.text(id)
		b.module(nil, spec)
		b.alias(s, id, nil, binding{module: spec, name: "*"})
		return
	case "use_declaration":
		first := n.NamedChild(0)
		b.rustUse(n.ChildByFieldName("argument"), s, "", s == b.top && first != nil && first.Kind() == "visibility_modifier")
		return
	case "scoped_identifier", "scoped_type_identifier":
		path, name := n.ChildByFieldName("path"), n.ChildByFieldName("name")
		spec := b.text(path)
		if t, ok := s.lookup("\x00derive:" + spec); ok {
			t.name += "::" + spec + "::" + b.text(name)
			b.use(path, s, spec, "")
			b.reference(name, t)
			return
		}
		if t, ok := s.lookup(spec); ok && t.name == "*" && t.module != "" {
			spec = t.module
		}
		b.module(path, spec)
		b.reference(name, binding{module: spec, name: b.text(name)})
		return
	case "function_item", "struct_item", "enum_item", "trait_item", "const_item", "static_item", "type_item":
		id := n.ChildByFieldName("name")
		kind := map[string]int{"function_item": 12, "struct_item": 23, "enum_item": 10, "trait_item": 11, "const_item": 14, "static_item": 13, "type_item": 5}[n.Kind()]
		exp := ""
		if s == b.top {
			exp = b.text(id)
		}
		b.define(id, s, kind, exp)
		inner := &scope{parent: s}
		b.rust(n.ChildByFieldName("parameters"), inner)
		b.rust(n.ChildByFieldName("return_type"), s)
		b.rust(n.ChildByFieldName("body"), inner)
		b.rust(n.ChildByFieldName("value"), s)
		return
	case "impl_item", "block":
		s = &scope{parent: s}
	case "let_declaration", "parameter":
		id := n.ChildByFieldName("pattern")
		if id != nil && id.Kind() == "identifier" {
			b.define(id, s, 13, "")
		}
		b.rust(n.ChildByFieldName("type"), s)
		b.rust(n.ChildByFieldName("value"), s)
		return
	case "identifier", "type_identifier":
		// A token tree does not classify fields. In log!(x.name), name
		// belongs to the receiver and cannot refer to a free function.
		if parent := n.Parent(); parent != nil && parent.Kind() == "token_tree" {
			if prev := n.PrevSibling(); prev != nil && prev.Kind() == "." {
				return
			}
		}
		b.use(n, s, b.text(n), "")
		return
	}
	for i := uint(0); i < n.NamedChildCount(); i++ {
		b.rust(n.NamedChild(i), s)
	}
}
