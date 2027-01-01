package lexical

import (
	"strings"

	ts "github.com/tree-sitter/go-tree-sitter"
)

// Follow declarator fields, never the identifiers inside parameter types.
func declarator(n *ts.Node) (id, params *ts.Node) {
	for n != nil {
		switch n.Kind() {
		case "identifier", "type_identifier", "field_identifier", "operator_name":
			return n, params
		case "function_declarator":
			params = n.ChildByFieldName("parameters")
		case "qualified_identifier", "template_function", "template_method":
			n = n.ChildByFieldName("name")
			continue
		case "parenthesized_declarator", "reference_declarator":
			n = n.NamedChild(0)
			continue
		}
		n = n.ChildByFieldName("declarator")
	}
	return nil, params
}

func nativeQualifiedName(id *ts.Node) *ts.Node {
	for p := id.Parent(); p != nil && p.Kind() == "qualified_identifier"; p = p.Parent() {
		id = p
	}
	return id
}

// Preserve pointer depth and qualifiers but ignore parameter names. A
// function pointer, pack or array needs more than this spelling comparison.
func nativeParameterType(src []byte, p *ts.Node) string {
	if p.Kind() != "parameter_declaration" && p.Kind() != "optional_parameter_declaration" {
		return ""
	}
	end := p.EndByte()
	if d := p.ChildByFieldName("declarator"); d != nil {
		switch d.Kind() {
		case "identifier", "pointer_declarator", "reference_declarator":
		default:
			return ""
		}
		name, params := declarator(d)
		if name == nil || params != nil || name.Kind() != "identifier" || d.EndByte() != name.EndByte() {
			return ""
		}
		end = name.StartByte()
	} else if p.Kind() == "optional_parameter_declaration" {
		return ""
	}
	return strings.Join(strings.Fields(string(src[p.StartByte():end])), " ")
}

func (b *builder) native(n *ts.Node, s *scope, ns string) {
	if n == nil {
		return
	}
	// Template parameters belong to the declaration only. The declared
	// class or function itself belongs to the enclosing namespace.
	decl := s
	if s.template {
		decl = s.parent
	}
	nodeKind := n.Kind()
	switch nodeKind {
	case "preproc_if", "preproc_ifdef":
		// Known branches were already flattened by parseTree. Remaining
		// conditional references cannot safely drive navigation or edits.
		if !b.unknownC && !headerGuard(n, b.src) {
			b.unknownC = true
			defer func() { b.unknownC = false }()
		}
	case "template_declaration":
		s = &scope{parent: s, template: true}
	case "type_parameter_declaration", "variadic_type_parameter_declaration":
		for i, count := uint(0), n.NamedChildCount(); i < count; i++ {
			if t := n.NamedChild(i); t.Kind() == "type_identifier" {
				b.define(t, s, 26, "")
				break
			}
		}
		return
	case "preproc_include":
		p := n.ChildByFieldName("path")
		if p != nil && (p.Kind() == "string_literal" || p.Kind() == "system_lib_string") {
			b.module(p, strings.Trim(b.text(p), "\""))
		} else if b.c != nil {
			b.c.opaqueInclude = true
		}
		return
	case "preproc_call":
		b.nativeUndef(n)
		return
	case "preproc_def", "preproc_function_def":
		b.nativeMacro(n)
		return
	case "namespace_definition":
		inner := &scope{parent: s}
		body := n.ChildByFieldName("body")
		prefix := ns + b.text(n.ChildByFieldName("name")) + "::"
		if body != nil && !b.unknownC && prefix != "::" {
			b.namespaces = append(b.namespaces, cppNamespace{b.span(body), prefix})
		}
		b.native(body, inner, prefix)
		return
	case "function_definition", "declaration", "type_definition", "parameter_declaration", "field_declaration":
		b.native(n.ChildByFieldName("type"), s, ns)
		for i, count := uint(0), n.ChildCount(); i < count; i++ {
			if n.FieldNameForChild(uint32(i)) != "declarator" {
				continue
			}
			d := n.Child(i)
			id, params := declarator(d)
			if id == nil || id.IsMissing() {
				if b.lang == "cpp" && nodeKind == "function_definition" && cppDestructor(params) != nil {
					b.nativeFunctionBody(n, params, &scope{parent: s})
				}
				continue
			}
			kind := 13
			if params != nil {
				kind = 12
			} else if nodeKind == "type_definition" {
				kind = 5
			}
			// A definition such as Sink::write does not introduce a bare
			// write in the translation unit.
			key := b.text(nativeQualifiedName(id))
			exp := ""
			if nodeKind == "parameter_declaration" {
				decl = s
			} else if decl == b.top || ns != "" {
				exp = ns + key
			}
			// A macro like TEST_F(suite,name) { ... } looks like a
			// function without a return type. Do not replace its header binding.
			if nodeKind == "function_definition" && n.ChildByFieldName("type") == nil && strings.Contains(b.text(id), "_") && strings.ToUpper(b.text(id)) == b.text(id) {
				b.use(id, s, b.text(id), "")
				b.native(n.ChildByFieldName("body"), &scope{parent: s}, "")
				continue
			}
			if b.c != nil {
				switch {
				case nodeKind == "field_declaration":
					if params == nil && b.defineCField(decl, id) {
						continue
					}
				case params != nil && decl == b.top:
					b.cFunction(n, d, id, params)
				case kind == 13:
					b.cVariable(decl, n, d, id)
				}
			}
			if params != nil && exp != "" && !b.unknownC {
				b.cppParameters(n, id, params)
			}
			b.defineKey(id, decl, kind, key, exp)
			if ns != "" && exp != "" {
				b.top.put(exp, b.exports[exp])
			}
			if params != nil {
				inner := &scope{parent: s}
				b.native(params, inner, "")
				b.nativeFunctionBody(n, params, inner)
			}
			b.native(d.ChildByFieldName("value"), s, ns)
		}
		return
	case "alias_declaration":
		// A using-alias binds the name on the left only after its type
		// has been looked up. Template parameters stay in the inner scope.
		b.native(n.ChildByFieldName("type"), s, ns)
		name := n.ChildByFieldName("name")
		if name == nil || n.HasError() {
			return
		}
		export := ""
		if decl == b.top || ns != "" {
			export = ns + b.text(name)
		}
		b.define(name, decl, 5, export)
		if ns != "" && export != "" {
			b.top.put(export, b.exports[export])
		}
		return
	case "struct_specifier", "class_specifier", "enum_specifier", "union_specifier":
		name := n.ChildByFieldName("name")
		body := n.ChildByFieldName("body")
		tagged := b.c != nil && ns == "" && nodeKind != "class_specifier" && name != nil && name.Kind() == "type_identifier" && !name.IsMissing()
		if body == nil {
			if tagged {
				b.use(name, s, cTagKey(nodeKind, b.text(name)), "")
			} else {
				b.native(name, s, ns)
			}
			return
		}
		if name != nil && name.Kind() == "template_type" {
			name = name.ChildByFieldName("name")
		}
		exp := ""
		if name != nil && (decl == b.top || ns != "") {
			exp = ns + b.text(name)
		}
		if tagged {
			key := cTagKey(nodeKind, b.text(name))
			if exp != "" {
				exp = key
			}
			b.defineKey(name, decl, 5, key, exp)
		} else {
			b.define(name, decl, 5, exp)
		}
		if ns != "" && exp != "" {
			b.top.put(exp, b.exports[exp])
		}
		for i, count := uint(0), n.NamedChildCount(); i < count; i++ {
			if c := n.NamedChild(i); c.Kind() == "base_class_clause" {
				b.native(c, s, ns)
			}
		}
		inner := &scope{parent: s}
		if b.c != nil {
			b.cRecordScope(n, decl, inner)
		}
		b.native(body, inner, "")
		return
	case "call_expression":
		if b.lang == "cpp" && !b.unknownC {
			b.cppCallSite(n)
		}
	case "field_expression":
		if b.c != nil {
			b.cField(n, s, ns)
			return
		}
	case "field_identifier":
		if b.c != nil {
			b.c.untyped = append(b.c.untyped, b.text(n))
		}
	case "compound_statement", "for_statement":
		s = &scope{parent: s}
	case "qualified_identifier":
		name := n
		for name != nil && name.Kind() == "qualified_identifier" {
			name = name.ChildByFieldName("name")
		}
		if name == nil {
			return
		}
		if name.Kind() == "template_function" || name.Kind() == "template_type" {
			b.native(name.ChildByFieldName("arguments"), s, ns)
			name = name.ChildByFieldName("name")
		}
		if name != nil && name.EndByte() >= n.StartByte() {
			key := string(b.src[n.StartByte():name.EndByte()])
			b.use(name, s, key, "")
		}
		return
	case "identifier", "type_identifier":
		b.use(n, s, b.text(n), "")
		return
	}
	for i, count := uint(0), n.NamedChildCount(); i < count; i++ {
		b.native(n.NamedChild(i), s, ns)
	}
}

// A namespace body cannot be represented by the C grammar. Retrying it
// as C on a recoverable error (often a namespace macro) can silently turn
// declarations into globals and does extra work for every transitive header.
// Require a named namespace node to exclude comments and macro bodies.
func hasCPPNamespace(n *ts.Node) bool {
	switch n.Kind() {
	case "namespace_definition":
		name, body := n.ChildByFieldName("name"), n.ChildByFieldName("body")
		return name != nil && !name.HasError() && body != nil && !body.IsMissing()
	case "translation_unit", "preproc_if", "preproc_ifdef", "preproc_elif", "preproc_elifdef", "preproc_else":
		for i, count := uint(0), n.NamedChildCount(); i < count; i++ {
			if hasCPPNamespace(n.NamedChild(i)) {
				return true
			}
		}
	}
	return false
}
