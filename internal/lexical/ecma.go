package lexical

import (
	"strings"

	ts "github.com/tree-sitter/go-tree-sitter"
)

func (b *builder) declare(n *ts.Node, s *scope, export string) {
	if n == nil || (n.Kind() != "identifier" && n.Kind() != "type_identifier") {
		return
	}
	name := b.text(n)
	span := b.span(n)
	b.declareBinding(s, name, span, binding{span: span})
	if s == b.top {
		kind := 13 // Variable
		switch n.Parent().Kind() {
		case "function_declaration", "generator_function_declaration", "function_signature":
			kind = 12
		case "class_declaration", "abstract_class_declaration":
			kind = 5
		case "interface_declaration", "type_alias_declaration":
			kind = 11
		case "enum_declaration":
			kind = 10
		}
		b.outline = append(b.outline, symbol{name, kind, span})
	}
	if export != "" && s == b.top {
		if export == "named" {
			export = name
		}
		b.exports[export] = binding{name: name}
	}
}
func (b *builder) imports(n *ts.Node, s *scope, mod string) {
	for i := uint(0); i < n.NamedChildCount(); i++ {
		c := n.NamedChild(i)
		var id, original *ts.Node
		var remote string
		switch c.Kind() {
		case "import_clause", "named_imports":
			b.imports(c, s, mod)
			continue
		case "identifier":
			id, remote = c, "default"
		case "namespace_import":
			id, remote = c.NamedChild(0), "*"
		case "import_specifier":
			original = c.ChildByFieldName("name")
			remote = b.text(original)
			id = c.ChildByFieldName("alias")
			if id == nil {
				id, original = original, nil
			}
		default:
			continue
		}
		if id == nil || mod == "" {
			continue
		}
		b.alias(s, id, original, binding{module: mod, name: remote})
	}
}
func (b *builder) walk(n *ts.Node, s *scope, export string) {
	if n == nil {
		return
	}
	if b.lang == "javascript" && b.commonJS(n, s) {
		return
	}
	// A module path resolves to the file itself, even for a side-effect
	// import. Named bindings resolve separately to the actual declaration.
	var module string
	if n.Kind() == "import_statement" || n.Kind() == "export_statement" {
		if source := n.ChildByFieldName("source"); source != nil {
			module = strings.Trim(b.text(source), "'\"")
			if strings.HasPrefix(module, "./") || strings.HasPrefix(module, "../") {
				b.module(source, module)
			}
		}
	}
	switch n.Kind() {
	case "import_statement":
		b.imports(n, s, module)
		return
	case "export_statement":
		export = "named"
		typeOnly := false
		for i := uint(0); i < n.ChildCount(); i++ {
			c := n.Child(i)
			switch c.Kind() {
			case "type":
				typeOnly = true
			case "*":
				if s == b.top && !typeOnly && module != "" {
					b.stars = append(b.stars, module)
				}
			case "default":
				export = "default"
			case "export_clause":
				for j := uint(0); j < c.NamedChildCount(); j++ {
					spec := c.NamedChild(j)
					name := spec.ChildByFieldName("name")
					if name == nil {
						continue
					}
					as := spec.ChildByFieldName("alias")
					alias := b.text(as)
					if alias == "" {
						alias = b.text(name)
					}
					target := binding{name: b.text(name), module: module}
					b.exports[alias] = target
					for _, id := range []*ts.Node{name, as} {
						if module == "" {
							b.use(id, s, target.name, "")
						} else if id != nil {
							b.refs = append(b.refs, ref{b.span(id), target})
						}
					}
				}
				return
			case "identifier":
				if export == "default" {
					b.exports["default"] = binding{name: b.text(c)}
				}
			}
		}
	case "function_declaration", "generator_function_declaration", "function_signature":
		b.declare(n.ChildByFieldName("name"), s, export)
		s = &scope{parent: s}
		export = ""
	case "class_declaration", "abstract_class_declaration", "interface_declaration", "enum_declaration", "type_alias_declaration", "variable_declarator":
		b.declare(n.ChildByFieldName("name"), s, export)
		export = ""
	case "for_in_statement":
		// Tree-sitter uses this node for both for-in and for-of. The loop
		// head has a direct left field instead of a variable_declarator.
		s = &scope{parent: s}
		if kind := n.ChildByFieldName("kind"); kind != nil && (kind.Kind() == "const" || kind.Kind() == "let") {
			b.declare(n.ChildByFieldName("left"), s, "")
		}
		export = ""
	case "statement_block", "method_definition", "function_expression", "arrow_function", "catch_clause", "for_statement":
		s = &scope{parent: s}
		b.declare(n.ChildByFieldName("parameter"), s, "")
		export = ""
	case "formal_parameters":
		for i := uint(0); i < n.NamedChildCount(); i++ {
			b.declare(n.NamedChild(i), s, "")
		}
	case "required_parameter", "optional_parameter":
		b.declare(n.ChildByFieldName("pattern"), s, "")
	case "identifier", "type_identifier", "shorthand_property_identifier":
		b.use(n, s, b.text(n), "")
		return
	case "member_expression":
		obj, prop := n.ChildByFieldName("object"), n.ChildByFieldName("property")
		if obj != nil && prop != nil && obj.Kind() == "identifier" {
			b.use(obj, s, b.text(obj), "")
			b.use(prop, s, b.text(obj), b.text(prop))
			return
		}
	}
	for i := uint(0); i < n.NamedChildCount(); i++ {
		b.walk(n.NamedChild(i), s, export)
	}
}

// CommonJS recognizes literal relative require calls and direct exports.
// Dynamic arguments, computed properties and arbitrary calls stay unresolved.
func (b *builder) commonJS(n *ts.Node, s *scope) bool {
	switch n.Kind() {
	case "variable_declarator":
		value := n.ChildByFieldName("value")
		if value == nil || value.Kind() != "call_expression" || b.text(value.ChildByFieldName("function")) != "require" {
			return false
		}
		args := value.ChildByFieldName("arguments")
		if args == nil || args.NamedChildCount() != 1 || args.NamedChild(0).Kind() != "string" {
			return false
		}
		source := args.NamedChild(0)
		spec := strings.Trim(b.text(source), "'\"")
		if !strings.HasPrefix(spec, "./") && !strings.HasPrefix(spec, "../") {
			return false
		}
		b.module(source, spec)
		id := n.ChildByFieldName("name")
		if id == nil {
			return true
		}
		if id.Kind() == "identifier" {
			b.alias(s, id, nil, binding{module: spec, name: commonDefault})
			return true
		}
		if id.Kind() == "object_pattern" {
			for i := uint(0); i < id.NamedChildCount(); i++ {
				part := id.NamedChild(i)
				switch part.Kind() {
				case "shorthand_property_identifier_pattern":
					b.alias(s, part, nil, binding{module: spec, name: b.text(part)})
				case "pair_pattern":
					key := part.ChildByFieldName("key")
					b.alias(s, part.ChildByFieldName("value"), key, binding{module: spec, name: b.text(key)})
				}
			}
			return true
		}
	case "assignment_expression":
		if s != b.top {
			return false
		}
		left, right := n.ChildByFieldName("left"), n.ChildByFieldName("right")
		if left == nil || right == nil || left.Kind() != "member_expression" {
			return false
		}
		prop := left.ChildByFieldName("property")
		switch b.text(left.ChildByFieldName("object")) {
		case "exports", "module.exports":
			if right.Kind() == "identifier" {
				b.exports[b.text(prop)] = binding{name: b.text(right)}
				b.use(prop, s, b.text(right), "")
			} else if right.Kind() == "function_expression" || right.Kind() == "arrow_function" {
				b.define(prop, s, 12, b.text(prop))
			}
		case "module":
			if b.text(prop) != "exports" {
				return false
			}
			if right.Kind() == "identifier" {
				b.exports["default"] = binding{name: b.text(right)}
			}
			if right.Kind() == "function_expression" || right.Kind() == "arrow_function" {
				id := right.ChildByFieldName("name")
				if id == nil {
					id = prop
				}
				b.define(id, s, 12, "default")
			}
			if right.Kind() == "object" {
				for i := uint(0); i < right.NamedChildCount(); i++ {
					c := right.NamedChild(i)
					if c.Kind() == "shorthand_property_identifier" {
						b.exports[b.text(c)] = binding{name: b.text(c)}
					}
					if c.Kind() == "pair" && c.ChildByFieldName("value") != nil && c.ChildByFieldName("value").Kind() == "identifier" {
						key, val := c.ChildByFieldName("key"), c.ChildByFieldName("value")
						b.exports[b.text(key)] = binding{name: b.text(val)}
						b.use(key, s, b.text(val), "")
					}
				}
			}
		}
	}
	return false
}
