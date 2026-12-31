package syntax

import ts "github.com/tree-sitter/go-tree-sitter"

// Rust uses : for declarations and bounds, :: in paths, and < and > for
// both generics and comparisons. Only visit the relevant grammar nodes.
// The main walk leaves comments, attribute token trees and macros opaque.
func rustSpacing(n *ts.Node, kind string, gap spaceBetween) {
	switch kind {
	case "function_item", "function_signature_item", "function_type", "closure_expression",
		"parameter", "let_declaration", "field_declaration", "field_initializer", "field_pattern",
		"type_arguments", "type_parameters", "constrained_type_parameter", "optional_type_parameter",
		"const_parameter", "where_predicate", "trait_bounds", "associated_type", "trait_item",
		"type_binding", "type_item", "const_item", "static_item", "use_list":
	default:
		return
	}
	count := n.ChildCount()
	if count < 2 {
		return
	}
	left := n.Child(0)
	for i := uint(1); i < count; i++ {
		right := n.Child(i)
		a, b := left.Kind(), right.Kind()
		switch {
		case b == ":" || b == "trait_bounds" || b == ",":
			gap(left, right, "")
		case (kind == "type_arguments" || kind == "type_parameters") && (a == "<" || b == ">"):
			gap(left, right, "")
		case kind == "use_list" && (a == "{" || b == "}"):
			gap(left, right, "")
		case a == ":" || a == "," || a == "->" || b == "->" || a == "+" || b == "+":
			gap(left, right, " ")
		case kind != "let_declaration" && (a == "=" || b == "="):
			// Shared operatorSpacing already handles let bindings.
			gap(left, right, " ")
		}
		left = right
	}
}
