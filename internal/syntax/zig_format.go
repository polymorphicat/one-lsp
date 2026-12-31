package syntax

import ts "github.com/tree-sitter/go-tree-sitter"

// Zig puts opening parentheses directly inside the call. Parameter colons
// and variable declarations have dedicated syntax nodes too.
func zigSpacing(n *ts.Node, kind string, gap spaceBetween) {
	switch kind {
	case "call_expression", "parameter", "variable_declaration", "function_declaration", "container_field":
	default:
		return
	}
	for i := uint(1); i < n.ChildCount(); i++ {
		a, b := n.Child(i-1), n.Child(i)
		switch {
		case b.Kind() == ":" || b.Kind() == ";":
			gap(a, b, "")
		case a.Kind() == ":" || a.Kind() == "=" || b.Kind() == "=" || a.Kind() == "parameters":
			gap(a, b, " ")
		case kind == "call_expression":
			switch {
			case b.Kind() == "(" || a.Kind() == "(" || b.Kind() == ")" || b.Kind() == ",":
				gap(a, b, "")
			case a.Kind() == ",":
				gap(a, b, " ")
			}
		}
	}
}
