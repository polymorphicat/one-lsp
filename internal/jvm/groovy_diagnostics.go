package jvm

import "strings"

// A dynamic Groovy method can accept values through runtime conversion.
// Only inspect explicit static-checking regions, honoring a nearer opt-out.
func (p *typePass) groovyChecked(n *node) bool {
	for outer := n.Parent(); outer != nil; outer = outer.Parent() {
		switch p.kind(outer) {
		case "method_declaration", "constructor_declaration", "class_declaration", "trait_declaration", "interface_declaration", "enum_declaration", "record_declaration":
		default:
			continue
		}
		for i, count := uint(0), outer.NamedChildCount(); i < count; i++ {
			a := outer.NamedChild(i)
			if p.kind(a) != "annotation" {
				continue
			}
			name := p.text(p.field(a, "name"))
			if path, ok := p.imports[name]; ok {
				name = path
			}
			switch name {
			case "groovy.transform.CompileDynamic", "CompileDynamic":
				return false
			case "groovy.transform.CompileStatic", "groovy.transform.TypeChecked":
				return p.field(a, "arguments") == nil
			case "CompileStatic", "TypeChecked":
				for _, star := range p.stars {
					if star == "groovy.transform" {
						return p.field(a, "arguments") == nil
					}
				}
			}
		}
	}
	return false
}

// Groovy truth, String conversion and numeric coercion are deliberately
// excluded. A string literal is not implicitly assignable to a primitive
// number in a statically checked method.
func groovyMismatch(expected, actual string) bool {
	switch expected {
	case "int", "long", "short", "byte", "double", "float":
		return actual == "String" || actual == "Boolean"
	}
	return false
}

// Method arguments have stricter conversion rules than assignments.
func (idx *Index) groovyWrongArgument(s *symbol, i int, actual string) bool {
	if actual == "" {
		return false
	}
	expected := s.params[i]
	switch expected {
	case "boolean":
		return actual == "String" || literalFamily(actual) == "number"
	case "String", "java.lang.String":
		return (actual == "Boolean" || literalFamily(actual) == "number") &&
			!s.file.javaTypeVariable(s.selection.Start, expected) && idx.parameterType(s.file, expected) == "java.lang.String"
	}
	return groovyMismatch(expected, actual)
}

func (p *typePass) groovyCheck(n *node) {
	var expected string
	var value *node
	code := "assignment"
	switch p.kind(n) {
	case "local_variable_declaration", "variable_declarator":
		value = p.field(n, "value")
		decl := n
		if p.kind(n) == "variable_declarator" {
			decl = n.Parent()
		}
		expected = p.text(p.field(decl, "type"))
	case "return_statement":
		code = "return"
		value = n.NamedChild(0)
		for parent := n.Parent(); parent != nil; parent = parent.Parent() {
			if p.kind(parent) == "closure" || p.kind(parent) == "lambda_expression" {
				return
			}
			if p.kind(parent) == "method_declaration" {
				expected = p.text(p.field(parent, "return_type"))
				break
			}
		}
	case "method_invocation":
		args := p.field(n, "arguments")
		r := p.expression(n)
		if args == nil || r == nil || r.arity() < 1 || r.arity() > 128 || int(args.NamedChildCount()) != r.arity() || !p.groovyChecked(n) {
			return
		}
		raw := *r
		raw.arguments = make([]argument, r.arity())
		matches := p.idx.resolveCandidates(p.file, &raw, 0)
		if len(matches) == 0 {
			return
		}
		for i, arg := range r.arguments {
			if arg.literal == "" {
				continue
			}
			var wants []string
			for _, s := range matches {
				if !s.callable() || s.file.partial || s.maxArgs != r.arity() || len(s.params) != r.arity() || !p.idx.groovyWrongArgument(s, i, arg.literal) {
					wants = nil
					break
				}
				wants = append(wants, s.params[i])
			}
			if len(wants) > 0 {
				p.report("argument", strings.Join(wants, " or "), arg.literal, args.NamedChild(uint(i)))
				return
			}
		}
		return
	default:
		return
	}
	if value != nil && expected != "" {
		if actual := p.callArgument(value).literal; groovyMismatch(expected, actual) && p.groovyChecked(n) {
			p.report(code, expected, actual, value)
		}
	}
}
