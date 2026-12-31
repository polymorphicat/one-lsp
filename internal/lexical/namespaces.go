package lexical

import (
	"strings"

	ts "github.com/tree-sitter/go-tree-sitter"
)

func namespaceName(name string) string {
	return strings.ReplaceAll(strings.TrimPrefix(name, "\\"), "\\", ".")
}

func (b *builder) declaredNamespace(prefix string) {
	b.spaces = append(b.spaces, prefix)
	if b.cs == nil {
		return
	}
	if b.cs.namespace != "" && b.cs.namespace != prefix {
		b.cs.namespace = ambiguous
		return
	}
	b.cs.namespace = prefix
}

// A C# namespace or PHP namespace can span arbitrary filenames. Index only
// qualified declarations and resolve them within the caller's own root.
func (b *builder) namespaced(n *ts.Node, s *scope, prefix string) {
	if n == nil {
		return
	}
	switch n.Kind() {
	case "comment":
		if b.lang == "php" {
			b.phpDoc(n, s)
		}
		return
	case "program", "compilation_unit":
		b.spaces = append(b.spaces, "")
		for i := uint(0); i < n.NamedChildCount(); i++ {
			c := n.NamedChild(i)
			if c.Kind() == "file_scoped_namespace_declaration" || (c.Kind() == "namespace_definition" && c.ChildByFieldName("body") == nil) {
				prefix = namespaceName(b.text(c.ChildByFieldName("name"))) + "."
				b.declaredNamespace(prefix)
				continue
			}
			b.namespaced(c, s, prefix)
		}
		return
	case "namespace_declaration", "namespace_definition":
		prefix += namespaceName(b.text(n.ChildByFieldName("name"))) + "."
		b.declaredNamespace(prefix)
		b.namespaced(n.ChildByFieldName("body"), s, prefix)
		return
	case "using_directive":
		b.csUsing(n, s)
		return
	case "namespace_use_clause":
		path := n.NamedChild(0)
		if path == nil {
			return
		}
		name := namespaceName(b.text(path))
		t := binding{module: qualified, name: name}
		b.reference(path, t)
		if alias := n.ChildByFieldName("alias"); alias != nil {
			b.alias(s, alias, nil, t)
		} else {
			s.put(name[strings.LastIndex(name, ".")+1:], t)
		}
		return
	case "require_once_expression", "require_expression", "include_expression", "include_once_expression":
		src := n.NamedChild(0)
		if src != nil && (src.Kind() == "string" || src.Kind() == "encapsed_string") && !strings.Contains(b.text(src), "$") {
			b.module(src, strings.Trim(b.text(src), "'\""))
		}
		return
	case "class_declaration", "struct_declaration", "interface_declaration", "record_declaration", "enum_declaration", "trait_declaration":
		id := n.ChildByFieldName("name")
		name := prefix + b.text(id)
		if b.cs != nil {
			name = csDeclaredName(n, name)
		}
		b.define(id, s, 5, name)
		if b.cs != nil && id != nil {
			b.csDeclareType(n, s, name)
		}
		if b.cs == nil || name == prefix+b.text(id) {
			s.put(b.text(id), binding{module: qualified, name: name})
		}
		body := &scope{parent: s}
		if b.cs != nil {
			b.csTypeParameters(n, body)
		}
		if b.php != nil && id != nil {
			b.phpDeclareType(n, body, name, prefix)
		}
		for i, count := uint(0), n.NamedChildCount(); i < count; i++ {
			c := n.NamedChild(i)
			switch c.Kind() {
			case "attribute_list":
				if b.cs != nil {
					b.csAttributes(c, body, prefix)
				}
			case "modifier":
				if b.lang == "csharp" && b.text(c) == "partial" {
					body.put(partialOwner, binding{name: name})
				}
			case "base_clause", "class_interface_clause", "base_list":
				if b.cs != nil {
					b.namespaced(c, body, prefix)
				} else {
					b.namespaced(c, s, prefix)
				}
			}
		}
		b.namespaced(n.ChildByFieldName("body"), body, name+".")
		return
	case "enum_member_declaration":
		if b.cs != nil {
			id := n.ChildByFieldName("name")
			if id != nil {
				b.define(id, s, 22, prefix+b.text(id))
				owner := strings.TrimSuffix(prefix, ".")
				b.cs.values = append(b.cs.values, csValue{owner: owner, name: b.text(id), typ: owner, kind: 20, static: true, public: true})
			}
			b.namespaced(n.ChildByFieldName("value"), s, prefix)
			return
		}
	case "function_definition", "method_declaration", "constructor_declaration", "property_declaration":
		id := n.ChildByFieldName("name")
		name := prefix + b.text(id)
		kind := 6
		if n.Kind() == "function_definition" {
			kind = 12
		}
		if n.Kind() == "property_declaration" {
			kind = 7
		}
		inner := &scope{parent: s}
		if b.cs != nil {
			b.csDeclaration(n, id, s, inner, prefix, kind)
		} else {
			b.define(id, s, kind, name)
			if n.Kind() == "property_declaration" {
				b.phpProperties(n, s, prefix)
			} else {
				b.phpSignature(n, id, s, inner, prefix)
			}
			b.namespaced(n.ChildByFieldName("type"), inner, prefix)
			b.namespaced(n.ChildByFieldName("return_type"), inner, prefix)
		}
		b.namespaced(n.ChildByFieldName("parameters"), inner, prefix)
		b.namespaced(n.ChildByFieldName("body"), inner, prefix)
		return
	case "declare_directive":
		if b.php != nil && strictTypes.MatchString(b.text(n)) {
			b.php.strict = true
		}
		return
	case "function_call_expression":
		b.phpArguments(n, n.ChildByFieldName("function"))
	case "invocation_expression":
		if b.cs != nil {
			b.csArguments(n, s, prefix)
		}
	case "member_binding_expression":
		if b.cs != nil {
			b.csMember(n.Parent().ChildByFieldName("condition"), n.ChildByFieldName("name"), s, prefix)
			return
		}
	case "member_call_expression", "nullsafe_member_call_expression", "nullsafe_member_access_expression":
		b.phpMember(n, s, prefix)
		return
	case "member_access_expression", "scoped_call_expression":
		if b.php != nil && n.Kind() == "member_access_expression" {
			b.phpMember(n, s, prefix)
			return
		}
		obj := n.ChildByFieldName("expression")
		if obj == nil {
			obj = n.ChildByFieldName("scope")
		}
		prop := n.ChildByFieldName("name")
		b.namespaced(obj, s, prefix)
		if b.cs != nil {
			b.csMember(obj, prop, s, prefix)
			return
		}
		b.phpArguments(n, prop)
		b.phpReceiver(obj, prop, s, prefix, true)
		if obj != nil && (obj.Kind() == "identifier" || obj.Kind() == "name" || obj.Kind() == "qualified_name" || obj.Kind() == "member_access_expression") {
			b.use(prop, s, namespaceName(b.text(obj)), b.text(prop))
		}
		b.namespaced(n.ChildByFieldName("arguments"), s, prefix)
		return
	case "argument":
		if b.cs != nil {
			label := n.ChildByFieldName("name")
			for i := uint(0); i < n.NamedChildCount(); i++ {
				c := n.NamedChild(i)
				if label == nil || label.Id() != c.Id() {
					b.namespaced(c, s, prefix)
				}
			}
			return
		}
	case "implicit_parameter":
		if b.cs != nil {
			b.define(n, s, 13, "")
			return
		}
	case "local_function_statement":
		if b.cs != nil {
			if n.HasError() {
				return
			}
			b.define(n.ChildByFieldName("name"), s, 12, "")
			inner := &scope{parent: s}
			b.namespaced(n.ChildByFieldName("type"), inner, prefix)
			b.namespaced(n.ChildByFieldName("parameters"), inner, prefix)
			b.namespaced(n.ChildByFieldName("body"), inner, prefix)
			return
		}
	case "foreach_statement":
		if b.cs != nil {
			b.csForeach(n, s, prefix)
			return
		}
	case "lambda_expression", "anonymous_method_expression", "switch_expression_arm", "indexer_declaration", "operator_declaration", "conversion_operator_declaration", "for_statement", "catch_clause":
		if b.cs != nil {
			s = &scope{parent: s}
		}
	case "declaration_expression", "declaration_pattern", "catch_declaration", "parameter", "simple_parameter", "property_promotion_parameter", "variable_declarator":
		name := n.ChildByFieldName("name")
		if b.cs != nil && name != nil {
			s = b.csVariable(n, name, s, prefix)
		} else {
			b.define(name, s, 13, "")
		}
		for i := uint(0); i < n.NamedChildCount(); i++ {
			c := n.NamedChild(i)
			if name == nil || c.Id() != name.Id() {
				b.namespaced(c, s, prefix)
			}
		}
		return
	case "assignment_expression":
		left := n.ChildByFieldName("left")
		if b.cs != nil && left != nil && left.Kind() == "identifier" && n.Parent().Kind() == "initializer_expression" {
			creation := n.Parent().Parent()
			if creation != nil && creation.Kind() == "object_creation_expression" {
				b.csMember(creation, left, s, prefix)
			}
			b.namespaced(n.ChildByFieldName("right"), s, prefix)
			return
		}
		if left != nil && left.Kind() == "variable_name" {
			if _, ok := s.lookup(b.text(left)); !ok {
				b.define(left, s, 13, "")
			} else {
				b.use(left, s, b.text(left), "")
			}
			if b.php != nil {
				b.phpAssignment(n, left, s, prefix)
			}
			b.namespaced(n.ChildByFieldName("right"), s, prefix)
			return
		}
	case "generic_name":
		if b.cs != nil && (csIsType(n) || n.Parent().Kind() == "member_access_expression") {
			b.csTypeReference(n, s, prefix)
			return
		}
	case "identifier", "name", "variable_name", "qualified_name":
		if b.cs != nil && (n.Kind() == "qualified_name" || csIsType(n)) {
			b.csTypeReference(n, s, prefix)
			return
		}
		b.use(n, s, namespaceName(b.text(n)), "")
		return
	case "block":
		s = &scope{parent: s}
	}
	for i := uint(0); i < n.NamedChildCount(); i++ {
		b.namespaced(n.NamedChild(i), s, prefix)
	}
}
