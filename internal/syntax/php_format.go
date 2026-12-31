package syntax

import ts "github.com/tree-sitter/go-tree-sitter"

// Only match direct children of PHP declarations and accesses. In particular,
// a type or named-argument colon has different spacing from a ternary colon.
func phpSpacing(n *ts.Node, kind string, gap spaceBetween) {
	switch kind {
	case "simple_parameter", "property_promotion_parameter", "property_element",
		"method_declaration", "function_definition", "anonymous_function", "arrow_function",
		"argument", "member_access_expression", "nullsafe_member_access_expression",
		"member_call_expression", "nullsafe_member_call_expression", "scoped_call_expression",
		"class_constant_access_expression":
	default:
		return
	}
	for i, count := uint(1), n.ChildCount(); i+1 < count; i++ {
		op := n.Child(i)
		left, right := "", ""
		switch op.Kind() {
		case "=":
			left, right = " ", " "
		case ":":
			right = " "
		case "->", "?->", "::":
		default:
			continue
		}
		gap(n.Child(i-1), op, left)
		gap(op, n.Child(i+1), right)
	}
}
