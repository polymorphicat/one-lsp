package syntax

import (
	"github.com/polymorphicat/one-lsp/internal/protocol"
	ts "github.com/tree-sitter/go-tree-sitter"
)

// Outline builds full declaration bodies and nesting only for a requested
// document. Workspace search retains smaller identifier selections.
func Outline(src []byte, grammar *ts.Language, language string) []*protocol.DocumentSymbol {
	if grammar == nil {
		return []*protocol.DocumentSymbol{}
	}
	o := outline{src: src, lang: language, pos: Positions(src)}
	visitNamed(src, grammar, func(n *ts.Node) { o.visit(n, 0, "") })
	roots := protocol.SymbolTree(o.items)
	if len(o.parameterProperties) != 0 {
		roots = o.liftParameterProperties(roots)
	}
	return roots
}

type outline struct {
	src                 []byte
	lang                string
	pos                 func(int) protocol.Position
	items               []protocol.DocumentSymbol
	parameterProperties map[protocol.Position]protocol.Position
}

func (o *outline) visit(n *ts.Node, base uint, detail string) {
	if o.lang == "rust" && detail == "" {
		switch n.Kind() {
		case "macro_invocation":
			o.macroInput(n)
			return
		case "attribute_item":
			o.derive(n)
			return
		}
	}
	kind := declarationKind(n, o.lang)
	if kind == 0 || n.HasError() {
		return
	}
	name := declaredName(n, o.lang)
	if name == nil {
		return
	}
	if o.lang == "typescript" || o.lang == "javascript" {
		switch name.Kind() {
		case "array_pattern", "object_pattern":
			o.ecmaBinding(name, kind)
			return
		}
		if o.lang == "typescript" && kind == 6 && o.isTSConstructor(n, name) {
			kind = 9
			if n.Kind() == "method_definition" {
				o.addParameterProperties(n.ChildByFieldName("parameters"), name)
			}
		}
	}
	start, end := declarationSpan(n, o.lang)
	o.add(name, kind, start, end, base, detail)
}

func (o *outline) add(id *ts.Node, kind int, start, end, base uint, detail string) {
	if id.IsMissing() || id.NamedChildCount() != 0 || id.EndByte() <= id.StartByte() ||
		id.StartByte() < start || id.EndByte() > end || end+base > uint(len(o.src)) {
		return
	}
	left, right := int(base+id.StartByte()), int(base+id.EndByte())
	o.items = append(o.items, protocol.DocumentSymbol{
		Name: string(o.src[left:right]), Kind: kind, Detail: detail,
		Range:     protocol.Range{Start: o.pos(int(start + base)), End: o.pos(int(end + base))},
		Selection: protocol.Range{Start: o.pos(left), End: o.pos(right)},
	})
}

// LSP SymbolKind values are independent of the language grammar.
func declarationKind(n *ts.Node, lang string) int {
	switch n.Kind() {
	case "function_definition", "function_declaration", "function_signature", "generator_function_declaration", "function_item":
		return 12
	case "method_definition", "method_signature", "abstract_method_signature", "method_declaration", "function_signature_item":
		return 6
	case "constructor_declaration", "constructor_signature", "constant_constructor_signature", "factory_constructor_signature", "redirecting_factory_constructor_signature":
		return 9
	case "record_declaration", "class_definition", "class_declaration", "abstract_class_declaration", "class_specifier":
		return 5
	case "struct_item", "struct_specifier", "struct_declaration":
		return 23
	case "enum_item", "enum_declaration", "enum_specifier":
		return 10
	case "interface_declaration", "trait_item", "interface_definition":
		return 11
	case "type_alias_declaration", "type_item":
		return 26
	case "container_field", "public_field_definition", "field_definition", "field_declaration":
		if lang == "typescript" {
			return 7
		}
		if lang == "cpp" && hasFunctionDeclarator(n) {
			return 6
		}
		return 8
	case "getter_signature", "setter_signature", "property_signature", "property_declaration":
		return 7
	case "macro_definition", "preproc_function_def", "preproc_def", "const_item", "static_item":
		return 14
	case "declaration":
		if (lang == "c" || lang == "cpp") && hasFunctionDeclarator(n) {
			return 12
		}
	case "type_definition":
		if lang == "c" || lang == "cpp" {
			return 26
		}
	case "enum_assignment", "enum_variant", "enum_member_declaration":
		return 22
	case "internal_module", "mod_item", "namespace_definition", "namespace_declaration":
		return 2
	case "assignment_statement":
		if lang == "lua" {
			return 13
		}
	case "field":
		if lang == "lua" {
			return 8
		}
	case "variable_declaration":
		if lang == "zig" {
			return 13
		}
	case "for_in_statement":
		if lang == "typescript" || lang == "javascript" {
			// A loop without a declaration keyword assigns an existing binding.
			if keyword := n.ChildByFieldName("kind"); keyword != nil {
				return ecmaVariableKind(keyword)
			}
		}
	case "variable_declarator":
		if lang == "typescript" || lang == "javascript" {
			return ecmaVariableKind(n.Parent().ChildByFieldName("kind"))
		}
		if lang == "csharp" {
			return 13
		}
	case "assignment":
		if lang == "python" {
			return 13
		}
	case "pair":
		if lang == "typescript" || lang == "javascript" {
			return 7
		}
	}
	return 0
}

func declaredName(n *ts.Node, lang string) *ts.Node {
	switch n.Kind() {
	case "for_in_statement":
		return n.ChildByFieldName("left")
	case "variable_declaration":
		return zigVariableName(n)
	case "assignment_statement":
		return luaAssignmentName(n)
	case "constructor_signature", "constant_constructor_signature", "factory_constructor_signature", "redirecting_factory_constructor_signature":
		if lang == "dart" {
			return dartConstructorName(n)
		}
	case "pair":
		return n.ChildByFieldName("key")
	case "assignment":
		left := n.ChildByFieldName("left")
		if left != nil && left.Kind() == "identifier" {
			return left
		}
		return nil
	case "function_definition", "declaration", "field_declaration", "type_definition":
		if lang == "c" || lang == "cpp" {
			return declaratorName(n)
		}
	}
	id := n.ChildByFieldName("name")
	if id == nil {
		return nil
	}
	switch id.Kind() {
	case "dot_index_expression":
		return id.ChildByFieldName("field")
	case "method_index_expression":
		return id.ChildByFieldName("method")
	}
	return id
}

func zigVariableName(n *ts.Node) *ts.Node {
	for i := uint(0); i < n.ChildCount(); i++ {
		keyword := n.Child(i)
		if keyword.Kind() != "const" && keyword.Kind() != "var" {
			continue
		}
		id := keyword.NextNamedSibling()
		if id != nil && id.Kind() == "identifier" {
			return id
		}
		return nil
	}
	return nil
}

func luaAssignmentName(n *ts.Node) *ts.Node {
	list := n.NamedChild(0)
	if list == nil || list.Kind() != "variable_list" || list.NamedChildCount() != 1 {
		return nil
	}
	left := list.ChildByFieldName("name")
	if left == nil {
		return nil
	}
	if left.Kind() == "dot_index_expression" {
		return left.ChildByFieldName("field")
	}
	if p := n.Parent(); p != nil && p.Kind() == "variable_declaration" && left.Kind() == "identifier" {
		return left
	}
	return nil
}

// Box.named selects named, and Box(...) selects Box. Factory constructors
// do not use the grammar's name field.
func dartConstructorName(n *ts.Node) *ts.Node {
	var name *ts.Node
	for i := uint(0); i < n.NamedChildCount(); i++ {
		x := n.NamedChild(i)
		switch x.Kind() {
		case "formal_parameter_list":
			return name
		case "identifier":
			name = x
		}
	}
	return nil
}

// Follow only the declarator path. A parameter or a return type cannot name
// the function, even when it is the first identifier in source order.
func declaratorName(n *ts.Node) *ts.Node {
	for n != nil {
		switch n.Kind() {
		case "identifier", "type_identifier", "field_identifier":
			return n
		case "qualified_identifier":
			n = n.ChildByFieldName("name")
		default:
			n = n.ChildByFieldName("declarator")
		}
	}
	return nil
}

func hasFunctionDeclarator(n *ts.Node) bool {
	for x := n.ChildByFieldName("declarator"); x != nil; x = x.ChildByFieldName("declarator") {
		if x.Kind() == "function_declarator" {
			return true
		}
	}
	return false
}

// Expanding to a statement is safe for a single binding. A second
// declarator in the same statement must stay outside the first one's body.
func singleBinding(n *ts.Node) *ts.Node {
	p := n.Parent()
	if p == nil || (p.Kind() != "lexical_declaration" && p.Kind() != "variable_declaration") {
		return n
	}
	for i := uint(0); i < p.NamedChildCount(); i++ {
		x := p.NamedChild(i)
		if x.Kind() == "variable_declarator" && x.StartByte() != n.StartByte() {
			return n
		}
	}
	if field := p.Parent(); field != nil && (field.Kind() == "field_declaration" || field.Kind() == "local_declaration_statement") {
		return field
	}
	return p
}

func declarationSpan(n *ts.Node, lang string) (uint, uint) {
	switch n.Kind() {
	case "for_in_statement":
		// A loop variable declares only its binding, never the loop body.
		left := n.ChildByFieldName("left")
		if value := n.ChildByFieldName("value"); value != nil {
			return left.StartByte(), value.EndByte()
		}
		return left.StartByte(), left.EndByte()
	case "assignment_statement":
		if p := n.Parent(); p != nil && p.Kind() == "variable_declaration" {
			n = p
		}
	case "variable_declarator":
		n = singleBinding(n)
	}
	if lang == "dart" && isDartSignature(n.Kind()) {
		if p := n.Parent(); p != nil && (p.Kind() == "method_signature" || p.Kind() == "declaration") {
			n = p
		}
		if next := n.NextSibling(); next != nil && next.Kind() == ";" {
			return n.StartByte(), next.EndByte()
		}
		if body := n.NextNamedSibling(); body != nil && body.Kind() == "function_body" && !body.HasError() {
			return n.StartByte(), body.EndByte()
		}
	}
	for p := n.Parent(); p != nil && !p.HasError(); p = p.Parent() {
		switch p.Kind() {
		case "export_statement", "decorated_definition", "ambient_declaration", "template_declaration":
			n = p
		default:
			return n.StartByte(), n.EndByte()
		}
	}
	return n.StartByte(), n.EndByte()
}

func isDartSignature(kind string) bool {
	switch kind {
	case "function_signature", "getter_signature", "setter_signature", "constructor_signature", "constant_constructor_signature", "factory_constructor_signature", "redirecting_factory_constructor_signature":
		return true
	}
	return false
}
