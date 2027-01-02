package lexical

import (
	"strings"

	ts "github.com/tree-sitter/go-tree-sitter"
)

// Each Julia module has its own global scope. A nested module cannot
// implicitly capture an enclosing module's names.
type juliaScanner struct {
	*builder
	owners map[*scope]string
}

func (b *builder) scanJulia(root *ts.Node) {
	j := juliaScanner{builder: b, owners: map[*scope]string{b.top: ""}}
	j.walk(root, b.top)
	// Resolve after walking so functions can refer to later globals and
	// declarations in a function shadow globals throughout that function.
	for _, u := range b.uses {
		if target, ok := j.bindUse(u); ok {
			b.refs = append(b.refs, ref{u.span, target})
		}
	}
}

func juliaChild(n *ts.Node, kind string) *ts.Node {
	if n != nil {
		for i, count := uint(0), n.NamedChildCount(); i < count; i++ {
			if c := n.NamedChild(i); c.Kind() == kind {
				return c
			}
		}
	}
	return nil
}

func juliaLast(n *ts.Node) *ts.Node {
	if count := n.NamedChildCount(); count > 0 {
		return n.NamedChild(count - 1)
	}
	return nil
}

func (j *juliaScanner) defineName(id *ts.Node, s *scope, kind int) {
	if id == nil || id.Kind() != "identifier" || id.IsMissing() {
		return
	}
	name := j.text(id)
	if strings.Trim(name, "_") == "" {
		return
	}
	_, duplicate := s.names[name]
	export := ""
	if s == j.top {
		export = name
	}
	j.define(id, s, kind, export)
	if duplicate {
		// Method selection needs argument types, including for local functions.
		s.put(name, binding{module: ambiguous})
	}
	if owner, global := j.owners[s]; global {
		if s != j.top {
			j.addMember(strings.TrimSuffix(owner, "."), symbol{name, kind, j.span(id)})
		}
		j.exports[owner+name] = s.names[name]
	}
}

func (j *juliaScanner) walk(n *ts.Node, s *scope) {
	if n == nil || n.IsExtra() || n.IsMissing() || n.IsError() {
		return
	}
	switch n.Kind() {
	case "identifier":
		j.use(n, s, j.text(n), "")
		return
	case "module_definition":
		id := n.ChildByFieldName("name")
		owner, global := j.owners[s]
		if !global || id == nil || id.Kind() != "identifier" || id.IsMissing() {
			return
		}
		j.defineName(id, s, 2)
		nested := &scope{}
		path := owner + j.text(id)
		j.exports[juliaModule+path] = binding{module: juliaModule}
		j.owners[nested] = path + "."
		nested.put(j.text(id), binding{module: included, name: path})
		j.walk(juliaChild(n, "block"), nested)
		return
	case "import_statement", "using_statement":
		j.directive(n, s)
		return
	case "export_statement", "public_statement":
		if owner, global := j.owners[s]; global {
			for i := uint(0); i < n.NamedChildCount(); i++ {
				id := n.NamedChild(i)
				if id.Kind() == "identifier" {
					if n.Kind() == "export_statement" {
						j.exports[juliaExport+owner+j.text(id)] = binding{module: juliaExport}
					}
					// Exports can precede their declarations.
					j.walk(id, &scope{parent: s})
				}
			}
		}
		return
	case "function_definition":
		if sig := juliaChild(n, "signature"); sig != nil {
			j.function(sig.NamedChild(0), juliaChild(n, "block"), s)
		}
		return
	case "struct_definition", "abstract_definition", "primitive_definition":
		j.typeDecl(n, s)
		return
	case "assignment":
		left, right := n.NamedChild(0), juliaLast(n)
		if left == nil || n.HasError() {
			return
		}
		if left.Kind() == "call_expression" || left.Kind() == "where_expression" ||
			left.Kind() == "typed_expression" && juliaChild(left, "call_expression") != nil {
			j.function(left, right, s)
			return
		}
		j.pattern(left, s, false)
		j.walk(right, s)
		return
	case "const_statement", "local_statement", "global_statement":
		left := juliaLast(n)
		if left == nil {
			return
		}
		if left.Kind() == "assignment" {
			j.walk(juliaLast(left), s)
			left = left.NamedChild(0)
		}
		if n.Kind() == "global_statement" && s.parent != nil {
			j.global(left, s)
		} else {
			j.pattern(left, s, n.Kind() == "local_statement")
		}
		return
	case "arrow_function_expression":
		if args := n.NamedChild(0); args != nil {
			j.walk(juliaLast(n), j.parameters(args, s))
		}
		return
	case "do_clause", "catch_clause", "for_statement", "let_statement":
		for i := uint(0); i < n.NamedChildCount(); i++ {
			child := n.NamedChild(i)
			if child.Kind() == "block" {
				j.walk(child, &scope{parent: s})
			} else if !child.IsExtra() {
				s = j.parameter(child, s)
			}
		}
		return
	case "comprehension_expression", "generator":
		// The body appears before its iteration variables in source order.
		for i := uint(1); i < n.NamedChildCount(); i++ {
			child := n.NamedChild(i)
			if child.Kind() == "for_clause" {
				for k := uint(0); k < child.NamedChildCount(); k++ {
					if pair := child.NamedChild(k); pair.Kind() == "for_binding" {
						s = j.parameter(pair, s)
					}
				}
			} else {
				j.walk(child, s)
			}
		}
		j.walk(n.NamedChild(0), s)
		return
	case "try_statement":
		for i := uint(0); i < n.NamedChildCount(); i++ {
			j.walk(n.NamedChild(i), &scope{parent: s})
		}
		return
	case "while_statement":
		s = &scope{parent: s}
	case "argument_list", "tuple_expression":
		// Named actuals and named tuple keys do not declare variables.
		for i := uint(0); i < n.NamedChildCount(); i++ {
			arg := n.NamedChild(i)
			if arg.Kind() == "assignment" {
				arg = juliaLast(arg)
			}
			j.walk(arg, s)
		}
		return
	case "field_expression":
		value, field := n.ChildByFieldName("value"), juliaLast(n)
		j.walk(value, s)
		if field == nil || field.Kind() != "identifier" {
			return
		}
		// Keep each selector anchored to the lexical root. A computed
		// receiver or a non-module component ends static resolution.
		path := j.text(field)
		for depth := 0; value != nil && depth < 16; depth++ {
			if value.Kind() == "identifier" {
				j.use(field, s, j.text(value), path)
				break
			}
			if value.Kind() != "field_expression" {
				break
			}
			part := juliaLast(value)
			if part == nil || part.Kind() != "identifier" {
				break
			}
			path = j.text(part) + "." + path
			value = value.ChildByFieldName("value")
		}
		return
	case "call_expression":
		if j.include(n, s) {
			return
		}
	case "quote_statement", "quote_expression", "macro_definition", "macrocall_expression",
		"macro_identifier", "interpolation_expression", "prefixed_string_literal", "prefixed_command_literal":
		return
	}
	for i, count := uint(0), n.NamedChildCount(); i < count; i++ {
		j.walk(n.NamedChild(i), s)
	}
}

// An ordinary assignment can update an enclosing local, but in a function
// the same spelling as a global normally creates a new local.
func (j *juliaScanner) pattern(n *ts.Node, s *scope, fresh bool) {
	if n == nil || n.IsExtra() || n.IsMissing() {
		return
	}
	switch n.Kind() {
	case "identifier":
		if !fresh {
			for p := s; p != nil && (p == s || p.parent != nil); p = p.parent {
				if _, exists := p.names[j.text(n)]; exists {
					j.walk(n, s)
					return
				}
			}
		}
		j.defineName(n, s, 13)
	case "typed_expression", "splat_expression":
		j.pattern(n.NamedChild(0), s, fresh)
		if n.Kind() == "typed_expression" {
			j.walk(juliaLast(n), s)
		}
	case "tuple_expression", "open_tuple":
		for i := uint(0); i < n.NamedChildCount(); i++ {
			j.pattern(n.NamedChild(i), s, fresh)
		}
	case "index_expression", "field_expression", "unary_typed_expression":
		j.walk(n, s)
	}
}

func (j *juliaScanner) global(n *ts.Node, s *scope) {
	if n == nil {
		return
	}
	switch n.Kind() {
	case "identifier":
		s.put(j.text(n), binding{module: juliaGlobal})
		j.walk(n, s)
	case "open_tuple", "tuple_expression":
		for i := uint(0); i < n.NamedChildCount(); i++ {
			j.global(n.NamedChild(i), s)
		}
	}
}

// Defaults, let initializers and ranges see only earlier bindings.
func (j *juliaScanner) parameter(n *ts.Node, s *scope) *scope {
	if n.Kind() == "assignment" || n.Kind() == "for_binding" {
		j.walk(juliaLast(n), s)
		if n.Kind() == "for_binding" && n.Child(0) != nil && n.Child(0).Kind() == "outer" {
			j.walk(n.NamedChild(0), s)
			return s
		}
		n = n.NamedChild(0)
	}
	// In f(Pen::Pen), the annotation belongs to the signature's outer
	// scope, before the new argument shadows the type in the body.
	if n != nil && n.Kind() == "typed_expression" {
		j.walk(juliaLast(n), s)
		n = n.NamedChild(0)
	}
	nested := &scope{parent: s}
	j.pattern(n, nested, true)
	return nested
}

func (j *juliaScanner) parameters(args *ts.Node, s *scope) *scope {
	if args.Kind() != "argument_list" {
		return j.parameter(args, s)
	}
	for i := uint(0); i < args.NamedChildCount(); i++ {
		if arg := args.NamedChild(i); !arg.IsExtra() {
			s = j.parameter(arg, s)
		}
	}
	return &scope{parent: s}
}

func (j *juliaScanner) typeParams(n *ts.Node, s *scope) {
	if n == nil {
		return
	}
	switch n.Kind() {
	case "identifier":
		j.defineName(n, s, 26)
	case "binary_expression":
		j.defineName(n.NamedChild(0), s, 26)
		j.walk(juliaLast(n), s)
	case "curly_expression":
		for i := uint(0); i < n.NamedChildCount(); i++ {
			j.typeParams(n.NamedChild(i), s)
		}
	}
}

func (j *juliaScanner) function(head, body *ts.Node, s *scope) {
	local := &scope{parent: s}
	for head != nil && head.Kind() == "where_expression" {
		j.typeParams(juliaLast(head), local)
		head = head.NamedChild(0)
	}
	if head != nil && head.Kind() == "typed_expression" {
		j.walk(juliaLast(head), local)
		head = head.NamedChild(0)
	}
	if head == nil || head.HasError() {
		return
	}
	switch head.Kind() {
	case "identifier":
		// A zero-method declaration has no concrete implementation.
		j.defineName(head, s, 13)
		return
	case "call_expression":
		name := head.NamedChild(0)
		if name == nil {
			return
		}
		switch name.Kind() {
		case "identifier":
			j.defineName(name, s, 12)
		case "field_expression":
			// A method extending a qualified function has an ordinary
			// lexical body, but does not declare a new bare global.
		default:
			return
		}
		head = juliaChild(head, "argument_list")
	}
	if head != nil && head.Kind() == "argument_list" {
		j.walk(body, j.parameters(head, local))
	}
}

func (j *juliaScanner) typeDecl(n *ts.Node, s *scope) {
	head := juliaChild(n, "type_head")
	if head == nil || head.HasError() {
		return
	}
	local := &scope{parent: s}
	id := head.NamedChild(0)
	if id != nil && id.Kind() == "binary_expression" {
		j.walk(juliaLast(id), local)
		id = id.NamedChild(0)
	}
	if id != nil && id.Kind() == "parametrized_type_expression" {
		j.typeParams(juliaChild(id, "curly_expression"), local)
		id = id.NamedChild(0)
	}
	if id == nil || id.Kind() != "identifier" {
		return
	}
	j.defineName(id, s, 23)
	if block := juliaChild(n, "block"); block != nil {
		for i := uint(0); i < block.NamedChildCount(); i++ {
			field := block.NamedChild(i)
			if field.Kind() == "typed_expression" {
				j.walk(juliaLast(field), local)
				field = field.NamedChild(0)
			}
			if field != nil && field.Kind() == "identifier" {
				j.addMember(j.text(id), symbol{j.text(field), 8, j.span(field)})
			}
		}
	}
}
