package jvm

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	"github.com/polymorphicat/one-lsp/internal/syntax"
	ts "github.com/tree-sitter/go-tree-sitter"
)

// Check scalar mismatches and nullable Kotlin values without treating an
// unknown type or incomplete classpath as an error.
// The request owns the tree and inferred locals, even for shared disk entries.
type typePass struct {
	builder
	idx          *Index
	inferred     map[*symbol]string
	nullable     map[*symbol]bool
	integerCalls map[uintptr]bool
	items        []protocol.Diagnostic
}

func (idx *Index) TypeProblems(ctx context.Context, uri string, data []byte) []protocol.Diagnostic {
	f := idx.files[uri]
	if f == nil || f.partial || f.gradle || f.build != "" {
		return nil
	}
	p := ts.NewParser()
	defer p.Close()
	if p.SetLanguage(Grammar(uri)) != nil {
		return nil
	}
	tree := syntax.Parse(p, data)
	if tree == nil {
		return nil
	}
	defer tree.Close()
	if tree.RootNode().HasError() {
		return nil
	}
	pass := typePass{builder: sourceBuilder(f, data), idx: idx, inferred: make(map[*symbol]string)}
	cursor := tree.Walk()
	defer cursor.Close()
	for len(pass.items) < 100 && (ctx == nil || ctx.Err() == nil) {
		n := cursor.Node()
		if n.IsNamed() {
			pass.check(n)
		}
		if cursor.GotoFirstChild() {
			continue
		}
		for !cursor.GotoNextSibling() {
			if !cursor.GotoParent() {
				return pass.items
			}
		}
	}
	return pass.items
}

func (p *typePass) actual(n *node, depth int) string {
	if n == nil || depth > maxDepth {
		return ""
	}
	switch n.Kind() {
	case "string", "string_literal", "multiline_string_literal":
		return "String"
	case "character_literal":
		return "Char"
	case "true", "false", "boolean_literal":
		return "Boolean"
	case "null_literal", "null":
		return "null"
	case "number_literal", "integer_literal", "decimal_integer_literal", "hex_integer_literal", "binary_integer_literal", "octal_integer_literal", "decimal_floating_point_literal", "hex_floating_point_literal", "float_literal", "real_literal":
		raw := strings.ToLower(p.text(n))
		if strings.HasSuffix(raw, "l") {
			return "Long"
		}
		if !strings.HasPrefix(raw, "0x") || strings.Contains(raw, "p") {
			if strings.HasSuffix(raw, "f") {
				return "Float"
			}
			if strings.ContainsAny(raw, ".ep") || strings.HasSuffix(raw, "d") {
				return "Double"
			}
		}
		return "Int"
	case "unary_expression":
		if !p.kotlin && !p.scala && (childToken(n, "+") || childToken(n, "-")) {
			typ := p.actual(n.ChildByFieldName("operand"), depth+1)
			return javaPromotion(typ, typ)
		}
	case "parenthesized_expression":
		return p.actual(n.NamedChild(0), depth+1)
	case "binary_expression":
		if s, types, _ := p.kotlinSingleTypeCall(n); s != nil {
			return simpleType(types.bind(s, s.typ))
		}
		l, r := n.ChildByFieldName("left"), n.ChildByFieldName("right")
		if l == nil || r == nil {
			return ""
		}
		a, b := p.actual(l, depth+1), p.actual(r, depth+1)
		if childToken(n, "+") && (a == "String" || !p.kotlin && b == "String") {
			return "String"
		}
		if childToken(n, "+") || childToken(n, "-") || childToken(n, "*") || childToken(n, "/") {
			if !p.kotlin && !p.scala {
				return javaPromotion(a, b)
			}
			if a == b && literalFamily(a) == "number" {
				return a
			}
		}
		return ""
	case "identifier":
		switch p.text(n) {
		case "true", "false":
			return "Boolean"
		case "null":
			return "null"
		}
	}
	ref := p.expression(n)
	if ref == nil {
		return ""
	}
	var result string
	matches := p.idx.resolve(p.file, ref, 0)
	for _, s := range matches {
		t := s.typ
		if pat, ok := s.file.patterns[s]; ok {
			t = p.idx.scalaPatternType(s, pat, depth+1)
		}
		if !p.kotlin && !p.scala && !s.file.kotlin && !s.file.scala && s.file.archive == "" {
			t = p.javaSourceType(n, ref, s, depth, len(matches) == 1)
		} else if p.kotlin && s.callable() && slices.Contains(s.file.kotlinTypeParams[s], s.typ) {
			if len(matches) != 1 {
				return ""
			}
			t = p.kotlinGenericResult(n, ref, s, depth)
		} else if s.resultInput > 0 && child(n, "type_arguments", "generic_function") == nil {
			order, ok := s.order(ref.arguments)
			if !ok {
				return ""
			}
			for i, a := range ref.arguments {
				if order.at(i)+1 == int(s.resultInput) {
					t = p.idx.argType(p.file, a, depth+1)
					break
				}
			}
		}
		if t == "" || t == "var" {
			t = p.inferred[s]
		}
		if t == "" || result != "" && t != result {
			return ""
		}
		result = t
	}
	return simpleType(result)
}

func incompatible(want, got string, kotlin bool, literal bool) bool {
	if got == "null" {
		if kotlin {
			return !strings.HasSuffix(want, "?") && literalFamily(simpleType(want)) != ""
		}
		switch want {
		case "boolean", "byte", "char", "short", "int", "long", "float", "double":
			return true
		}
		return false
	}
	expected := simpleType(want)
	if kotlin && strings.HasSuffix(got, "?") {
		if !strings.HasSuffix(want, "?") && literalFamily(expected) != "" {
			return true
		}
		got = strings.TrimSuffix(got, "?")
	}
	a, b := literalFamily(expected), literalFamily(got)
	if a == "" || b == "" || got == expected {
		return false
	}
	if kotlin {
		if literal && got == "Int" && (expected == "Byte" || expected == "Short" || expected == "Long") {
			return false
		}
		return true
	}
	// Java primitive promotion, boxing and constant narrowing.
	if (a == "number" || a == "Char") && (b == "number" || b == "Char") {
		if literal && got == "Int" {
			return false
		}
		return (got == "Double" && expected != "Double") || (got == "Float" && expected != "Double") || (got == "Long" && expected != "Float" && expected != "Double")
	}
	return a != b
}

func (p *typePass) literal(n *node) bool {
	if p.kotlin {
		for i := 0; i < maxDepth && n.Kind() == "parenthesized_expression" && n.NamedChildCount() == 1; i++ {
			n = n.NamedChild(0)
		}
	}
	return strings.Contains(n.Kind(), "literal") || p.integerCalls != nil && p.integerCalls[n.Id()]
}

func (p *typePass) mismatch(expected string, n *node) (string, bool) {
	if n == nil || expected == "" {
		return "", false
	}
	got := p.valueType(n)
	// On reassignment the left side is a simplified type, so the
	// primitive/boxed distinction needed by javaMismatch is unavailable.
	if !p.kotlin && !p.scala && n.Parent().Kind() != "assignment_expression" {
		return got, p.javaMismatch(expected, got, n)
	}
	return got, incompatible(expected, got, p.kotlin, p.literal(n))
}

func (p *typePass) report(code, want, got string, n *node) {
	p.items = append(p.items, protocol.Diagnostic{Range: p.span(n), Code: "jvm." + code, Severity: 1, Source: "one-lsp-jvm", Message: fmt.Sprintf("Expected %s, found %s", want, got)})
}

func (p *typePass) argumentMismatch(expected, got string, n *node, javaSource bool) bool {
	if javaSource {
		return p.javaMismatch(expected, got, nil)
	}
	return incompatible(expected, got, p.kotlin, p.literal(n))
}

func (p *typePass) callTypes(n *node) {
	args := child(n, "value_arguments", "argument_list", "arguments")
	r := p.expression(n)
	if r == nil || r.arity() < 0 || args == nil || r.arity() > 128 {
		return
	}
	var nodes []*node
	for i := uint(0); i < args.NamedChildCount(); i++ {
		a := args.NamedChild(i)
		if a.IsExtra() {
			continue
		}
		if p.scala && a.Kind() == "assignment_expression" {
			a = a.ChildByFieldName("right")
			if a == nil {
				return
			}
		}
		if a.Kind() == "value_argument" {
			if a.NamedChildCount() == 2 && childToken(a, "=") {
				a = a.NamedChild(1)
			} else if a.NamedChildCount() == 1 && !childToken(a, "=") {
				a = a.NamedChild(0)
			} else {
				return
			}
		}
		nodes = append(nodes, a)
	}
	if len(nodes) != r.arity() {
		return
	}
	// Navigation drops incompatible overloads. Keep all same-arity candidates
	// here, and diagnose a position only if every candidate rejects it.
	raw := *r
	raw.arguments = make([]argument, len(nodes))
	named := false
	for i, a := range r.arguments {
		raw.arguments[i].name = a.name
		named = named || a.name != ""
	}
	candidates := p.idx.resolveCandidates(p.file, &raw, 0)
	if len(candidates) == 0 {
		// Scala permits application with implicit or curried parameter lists.
		if p.scala {
			return
		}
		// For arity errors require a unique declaration in this source
		// file. Incomplete classpaths cannot establish an overload set.
		raw.arguments = nil
		all := p.idx.resolve(p.file, &raw, 0)
		if len(all) == 1 {
			s := all[0]
			if named && s.file == p.file && s.callable() && s.extension == "" && s.owner == p.pkg {
				if _, ok := s.order(r.arguments); !ok {
					p.items = append(p.items, protocol.Diagnostic{Range: p.span(args), Code: "jvm.namedArguments", Source: "one-lsp-jvm", Severity: 1, Message: "Arguments do not match the declared parameter names or required parameters"})
					return
				}
			}
			if s.callable() && s.file == p.file && s.minArgs == s.maxArgs && s.maxArgs != len(nodes) && s.extension == "" && s.name == r.name && n.Parent() != nil && n.Parent().Kind() != "call_expression" {
				p.items = append(p.items, protocol.Diagnostic{Range: p.span(args), Code: "jvm.arity", Source: "one-lsp-jvm", Severity: 1, Message: fmt.Sprintf("Expected %d arguments, found %d", s.maxArgs, len(nodes))})
			}
		}
		return
	}
	var explicit javaTypeArguments
	var ktTypes kotlinTypeArguments
	if p.kotlin {
		ktTypes = p.kotlinTypeArguments(n)
	} else if !p.scala {
		explicit = p.javaTypeArguments(n)
	}
	orders := make([]parameterOrder, len(candidates))
	for j, s := range candidates {
		if !s.callable() || s.maxArgs < 0 || len(s.params) < len(nodes) || s.file.partial || !p.kotlin && !s.file.scala && s.extension != "" {
			return
		}
		if named && len(s.formals) != len(s.params) {
			return
		}
		order, ok := s.order(r.arguments)
		if !ok {
			return
		}
		orders[j] = order
	}
	for i, arg := range nodes {
		got := p.valueType(arg)
		if got == "" {
			continue
		}
		var expected []string
		for j, s := range candidates {
			t := s.params[orders[j].at(i)]
			javaSource := !p.kotlin && !p.scala && s.javaMethod() && s.file.archive == ""
			var typeParam bool
			if javaSource {
				t, typeParam = explicit.bind(s, t)
			} else if p.kotlin && s.file.kotlin {
				t = ktTypes.bind(s, t)
			}
			actual := got
			if p.kotlin && (!s.file.kotlin || s.file.archive != "") {
				// Platform and binary parameters may accept nullable values.
				actual = strings.TrimSuffix(got, "?")
			}
			if got == "null" && s.file.kotlin != p.kotlin ||
				!p.argumentMismatch(t, actual, arg, javaSource) ||
				javaSource && !typeParam && p.javaDeclaredScalar(s, t) == "" {
				expected = nil
				break
			}
			expected = append(expected, t)
		}
		if len(expected) > 0 {
			p.report("argument", strings.Join(expected, " or "), got, arg)
			return
		}
	}
}

func (p *typePass) check(n *node) {
	if p.groovy {
		p.groovyCheck(n)
		return
	}
	var expected string
	var value, id *node
	code := "assignment"
	switch n.Kind() {
	case "parameter":
		p.kotlinNullable(n)
		return
	case "navigation_expression":
		p.kotlinNavigation(n)
		return
	case "binary_expression":
		if s, types, arg := p.kotlinSingleTypeCall(n); s != nil {
			want := types.bind(s, s.params[0])
			if got, bad := p.mismatch(want, arg); bad {
				p.report("argument", want, got, arg)
			}
		}
		return
	case "method_invocation", "call_expression":
		p.callTypes(n)
		return
	case "if_statement", "if_expression", "while_statement", "do_statement", "do_while_statement":
		expected = "Boolean"
		if !p.kotlin && !p.scala {
			expected = "boolean"
		}
		code = "condition"
		value = n.ChildByFieldName("condition")
	case "val_definition", "var_definition":
		expected = p.text(n.ChildByFieldName("type"))
		id = n.ChildByFieldName("pattern")
		value = n.ChildByFieldName("value")
	case "function_definition":
		code = "return"
		expected = p.text(n.ChildByFieldName("return_type"))
		value = n.ChildByFieldName("body")
	case "variable_declarator":
		if n.Parent() == nil || child(n, "dimensions") != nil {
			return
		}
		expected = p.text(n.Parent().ChildByFieldName("type"))
		id = n.ChildByFieldName("name")
		value = n.ChildByFieldName("value")
	case "property_declaration":
		v := child(n, "variable_declaration")
		if v == nil || !childToken(n, "=") {
			return
		}
		expected = p.text(child(v, "user_type", "nullable_type"))
		id = child(v, "identifier")
		value = n.NamedChild(n.NamedChildCount() - 1)
		if p.kotlin && childToken(n, "val") && value.Kind() == "identifier" && p.text(value) == "null" {
			p.kotlinNullable(v)
		}
	case "assignment_expression", "assignment":
		// In connect(name = value) the label names a formal parameter.
		// callTypes checks its value against the selected overload.
		if p.scala && n.Parent() != nil && n.Parent().Kind() == "arguments" {
			return
		}
		if !childToken(n, "=") {
			return
		}
		left := n.ChildByFieldName("left")
		value = n.ChildByFieldName("right")
		if !p.kotlin && !p.scala && p.javaReassignment(left, value) {
			return
		}
		expected = p.actual(left, 0)
		// A simplified reference type no longer carries nullability.
		if p.actual(value, 0) == "null" {
			return
		}
	case "function_body", "return_statement", "return_expression":
		if n.NamedChildCount() == 0 || n.Kind() == "function_body" && !childToken(n, "=") {
			return
		}
		code = "return"
		value = n.NamedChild(n.NamedChildCount() - 1)
		for parent := n.Parent(); parent != nil; parent = parent.Parent() {
			if parent.Kind() == "lambda_expression" || parent.Kind() == "lambda_literal" {
				return
			}
			if parent.Kind() == "method_declaration" {
				expected = p.text(parent.ChildByFieldName("type")) + p.javaDimensions(parent)
				break
			}
			if parent.Kind() == "function_declaration" {
				params := child(parent, "function_value_parameters")
				if params != nil {
					typ := params.NextNamedSibling()
					if typ != nil && (typ.Kind() == "user_type" || typ.Kind() == "nullable_type") {
						expected = p.text(typ)
					}
				}
				break
			}
		}
	default:
		return
	}
	if value == nil {
		return
	}
	if id != nil && (expected == "" || expected == "var") {
		if r := p.expression(id); r != nil && r.decl != nil {
			p.inferred[r.decl] = p.actual(value, 0)
		}
		return
	}
	if got, bad := p.mismatch(expected, value); bad {
		if !p.kotlin && !p.scala && (id != nil || code == "return") && p.javaScalar(p.file, p.position(value.StartPosition()), expected) == "" {
			return
		}
		p.report(code, expected, got, value)
	}
}
