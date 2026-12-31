package syntax

import ts "github.com/tree-sitter/go-tree-sitter"

// A declaration's colon attaches to the name; a supertype colon has
// spaces on both sides. Other colons (annotations, callable references)
// and safe calls are deliberately left alone.
func kotlinSpacing(n *ts.Node, kind string, gap spaceBetween) {
	switch kind {
	case "parameter", "class_parameter", "variable_declaration", "function_declaration",
		"class_declaration", "object_declaration", "value_argument", "function_value_parameters",
		"binary_expression", "lambda_literal", "when_entry", "call_expression":
	default:
		return
	}
	for i, count := uint(1), n.ChildCount(); i < count; i++ {
		a, b := n.Child(i-1), n.Child(i)
		left, right := a.Kind(), b.Kind()
		switch {
		case right == ":" && kind != "class_declaration" && kind != "object_declaration":
			gap(a, b, "")
		case left == ":" || right == ":" || left == "?:" || right == "?:" ||
			left == "=" || right == "=" || left == "->" || right == "->":
			gap(a, b, " ")
		case kind == "lambda_literal" && count > 2 && (left == "{" || right == "}"),
			kind == "call_expression" && right == "annotated_lambda":
			gap(a, b, " ")
		}
	}
}
