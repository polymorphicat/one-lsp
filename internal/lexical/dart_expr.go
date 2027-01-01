package lexical

import (
	"strings"

	ts "github.com/tree-sitter/go-tree-sitter"
)

func dartFunctionNode(n *ts.Node) *ts.Node {
	for i := uint(0); i < n.NamedChildCount(); i++ {
		c := n.NamedChild(i)
		switch c.Kind() {
		case "function_signature", "getter_signature", "setter_signature", "constructor_signature",
			"constant_constructor_signature", "factory_constructor_signature", "redirecting_factory_constructor_signature":
			return c
		}
	}
	return nil
}

func (d *dartScanner) function(n, sig *ts.Node, s *scope) {
	nested := &scope{parent: s}
	id := sig.ChildByFieldName("name")
	args := dartChild(sig, "formal_parameter_list")
	decl := dartDecl{kind: dartFunction, getter: sig.Kind() == "getter_signature"}
	if sig.EndByte()-sig.StartByte() <= 2048 {
		decl.label = d.text(sig)
	}
	if s == d.member {
		decl.kind = dartMethod
		decl.static = n.Child(0).Kind() == "static"
	}
	var original *ts.Node
	if strings.Contains(sig.Kind(), "constructor_signature") {
		decl.kind, decl.static = dartConstructor, true
		for i := uint(0); i < sig.NamedChildCount(); i++ {
			part := sig.NamedChild(i)
			if part.Kind() == "formal_parameter_list" {
				break
			}
			if part.Kind() != "identifier" {
				continue
			}
			original, id = id, part
		}
		if original != nil && original.Id() == id.Id() {
			original = nil
		}
	}
	if id == nil || id.IsMissing() {
		return
	}
	// A constructor declaration exposes two symbols. The class name is
	// retained on named constructors, independently of the suffix.
	if original != nil {
		d.use(original, s, d.text(original), d.text(original))
	}
	decl.params = d.parameters(args, nested)
	header := n
	if lambda := n.Parent(); lambda != nil && lambda.Kind() == "lambda_expression" {
		if local := lambda.Parent(); local != nil && local.Kind() == "local_function_declaration" {
			header = local
		}
	}
	d.docScope(header, nested)
	for i := uint(0); i < sig.NamedChildCount(); i++ {
		child := sig.NamedChild(i)
		if child.Kind() == "formal_parameter_list" || child.Kind() == "identifier" {
			continue
		}
		d.walk(child, nested)
	}
	if decl.kind == dartConstructor {
		// A named constructor can have the same spelling as an instance field.
		decl.key = d.class + ".new"
		if original != nil {
			// The first explicit constructor disables the implicit unnamed one.
			if _, exists := d.exports[decl.key]; !exists {
				d.exports[decl.key] = binding{module: dartNoDefault}
			}
			decl.key += "." + d.text(id)
		}
		target := binding{span: d.span(id)}
		if previous, exists := d.exports[decl.key]; exists && previous.module != dartNoDefault {
			d.exports[decl.key] = binding{module: ambiguous}
		} else {
			d.exports[decl.key] = target
		}
		d.reference(id, target)
		d.outline = append(d.outline, symbol{decl.key, dartConstructor, target.span})
		d.annotate(id, s, decl)
	} else {
		decl.typ.name = d.typePath(sig, id)
		d.record(id, s, decl)
		d.resultRule(sig, id, nested)
	}
	if sig.Id() != n.Id() {
		for i := uint(0); i < n.NamedChildCount(); i++ {
			c := n.NamedChild(i)
			if c.Id() != sig.Id() {
				d.walk(c, nested)
			}
		}
	}
	d.functionBody(n, nested, decl.typ.name)
}

// Operators have a parameter list and a body but no identifier to index.
func (d *dartScanner) operator(n, sig *ts.Node, s *scope) {
	nested := &scope{parent: s}
	d.docScope(n, nested)
	args := dartChild(sig, "formal_parameter_list")
	d.parameters(args, nested)
	d.children(sig, nested, args)
	d.functionBody(n, nested, d.typePath(sig, args))
}

func (d *dartScanner) functionBody(n *ts.Node, nested *scope, result string) {
	body := dartNext(n)
	if body == nil || body.Kind() != "function_body" {
		return
	}
	previous := d.result
	d.result = result
	if body.Child(0).Kind() == "=>" {
		d.checkResult(body)
	}
	d.children(body, nested, nil)
	d.result = previous
}

func (d *dartScanner) parameters(params *ts.Node, s *scope) []dartParam {
	if params == nil {
		return nil
	}
	var out []dartParam
	for i := uint(0); i < params.NamedChildCount(); i++ {
		arg := params.NamedChild(i)
		if arg.Kind() == "optional_formal_parameters" {
			out = append(out, d.parameters(arg, s)...)
			continue
		}
		if arg.Kind() != "formal_parameter" {
			d.walk(arg, s)
			continue
		}
		id := arg.ChildByFieldName("name")
		if id == nil {
			id = dartChild(arg, "identifier")
		}
		field := dartChild(arg, "constructor_param")
		forward := dartChild(arg, "super_formal_parameter")
		if id == nil {
			id = dartChild(forward, "identifier")
		}
		if id == nil {
			id = dartChild(field, "identifier")
		}
		if id == nil {
			continue
		}
		// The optional explicit type in "Item this.value" or "Item super.value"
		// lives inside the forwarding parameter rather than next to it.
		owner := arg
		if forward != nil {
			owner = forward
		} else if field != nil {
			owner = field
		}
		if owner != arg {
			d.children(owner, s, id)
		}
		typ := d.typePath(owner, id)
		param := dartParam{name: d.text(id), label: d.text(arg), typ: typ, named: params.Child(0).Kind() == "{", span: d.span(id)}
		param.required = params.Kind() == "formal_parameter_list"
		if prev := arg.PrevSibling(); prev != nil && prev.Kind() == "required" {
			param.required = true
			param.label = "required " + param.label
		}
		if forward != nil {
			d.use(id, s.parent, "super", "super."+param.name)
		} else if field != nil {
			// Field-formal parameters share the field's name, including labels
			// on named constructor arguments.
			d.use(id, s.parent, param.name, param.name)
		} else {
			d.record(id, s, dartDecl{kind: dartVariable, label: param.label, typ: binding{name: typ}})
			if fn := dartChild(arg, "function_type"); fn != nil {
				d.callbackInput(fn, id, s)
			}
			d.children(arg, s, id)
		}
		out = append(out, param)
	}
	return out
}

func dartQualified(n *ts.Node) bool {
	prev := n.PrevSibling()
	if prev == nil || prev.Kind() != "." {
		return false
	}
	before := n.PrevNamedSibling()
	return before != nil && before.Kind() == "type_identifier"
}

func dartArguments(n *ts.Node) *ts.Node {
	if n == nil {
		return nil
	}
	switch n.Kind() {
	case "arguments":
		return n
	case "selector":
		n = dartChild(n, "argument_part")
	}
	return dartChild(n, "arguments")
}
func dartSelector(n *ts.Node) *ts.Node {
	if n == nil {
		return nil
	}
	if n.Kind() == "selector" {
		n = n.NamedChild(0)
	}
	if n != nil && (n.Kind() == "unconditional_assignable_selector" || n.Kind() == "conditional_assignable_selector") {
		return n
	}
	return nil
}
func dartIndex(n *ts.Node) *ts.Node {
	return dartChild(dartSelector(n), "index_selector")
}

// Dart's grammar puts call and property selectors after the receiver as
// siblings. A path carries only identifiers and call markers, never source
// expressions, and is bounded for deeply chained generated code.
func (d *dartScanner) path(start *ts.Node, s *scope) string {
	root := d.text(start)
	path := root
	token, node := start, start
	for step := 0; step < 24 && len(path) < 512; step++ {
		next := dartNext(node)
		if next != nil && next.Kind() == "type_arguments" && start.Kind() == "type_identifier" {
			next = dartNext(next)
		}
		if args := dartArguments(next); args != nil {
			path += "()"
			if s != nil {
				d.call(token, args, s, root, path)
			}
			next = dartNext(next)
		}
		if s != nil && path != "this" && path != "super" {
			d.use(token, s, root, path)
		}
		for next != nil && next.Kind() == "selector" {
			if dartIndex(next) != nil {
				path += ".[]"
			} else if d.text(next) != "!" {
				break
			}
			next = dartNext(next)
		}
		if next == nil {
			return path
		}
		token = dartChild(dartSelector(next), "identifier")
		if token == nil && (next.Kind() == "type_identifier" || next.Kind() == "identifier") && dartQualified(next) {
			token = next
		}
		if token == nil {
			return path
		}
		path += "." + d.text(token)
		node = next
	}
	return ""
}

func (d *dartScanner) infer(value *ts.Node) string {
	if value == nil {
		return ""
	}
	switch value.Kind() {
	case "identifier", "this", "super", "type_identifier":
		return d.path(value, nil)
	case "const_object_expression", "new_expression":
		return d.infer(dartChild(value, "type_identifier"))
	case "await_expression":
		if path := d.infer(value.NamedChild(0)); path != "" {
			return path + ".~"
		}
	case "unary_expression", "parenthesized_expression":
		return d.infer(value.NamedChild(0))
	}
	return ""
}
