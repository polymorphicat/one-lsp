package syntax

import ts "github.com/tree-sitter/go-tree-sitter"

// A Dart argument selector is the next sibling of its callee. Unwrap only
// property selectors, never an inner call or the contents of an index.
func dartCallee(n *ts.Node) *ts.Node {
	if n == nil {
		return nil
	}
	id := n.PrevNamedSibling()
	for id != nil && id.NamedChildCount() != 0 {
		switch id.Kind() {
		case "selector", "unconditional_assignable_selector", "conditional_assignable_selector":
			id = id.NamedChild(id.NamedChildCount() - 1)
		default:
			return nil
		}
	}
	return id
}

// Keep Dart's optional parameter groups intact. Named-argument colons have
// different spacing from a conditional, map literal or statement label.
func dartSpacing(n *ts.Node, kind string, gap spaceBetween) {
	switch kind {
	case "formal_parameter_list":
		listSpacing(n, gap)
	case "function_body", "function_expression_body":
		if prev := n.PrevSibling(); prev != nil && n.ChildCount() > 0 {
			gap(prev, n.Child(0), " ")
		}
		if kind == "function_expression_body" {
			operatorSpacing(n, "function_body", gap)
		}
	case "initialized_variable_definition", "initialized_identifier", "static_final_declaration":
		operatorSpacing(n, "variable_declarator", gap)
	case "named_argument":
		if n.ChildCount() > 1 && n.Child(0).Kind() == "label" {
			label := n.Child(0)
			if label.ChildCount() == 2 && label.Child(1).Kind() == ":" {
				gap(label.Child(0), label.Child(1), "")
			}
			gap(label, n.Child(1), " ")
		}
	case "selector":
		if prev := n.PrevSibling(); prev != nil && n.ChildCount() > 0 && n.Child(0).Kind() == "argument_part" {
			gap(prev, n.Child(0), "")
		}
	case "additive_expression", "multiplicative_expression", "equality_expression", "relational_expression":
		for i := uint(1); i+1 < n.ChildCount(); i++ {
			op := n.Child(i)
			switch op.Kind() {
			case "additive_operator", "multiplicative_operator", "equality_operator", "relational_operator":
				gap(n.Child(i-1), op, " ")
				gap(op, n.Child(i+1), " ")
			}
		}
	}
}
