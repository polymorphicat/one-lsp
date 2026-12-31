package syntax

import ts "github.com/tree-sitter/go-tree-sitter"

// In Python only annotated defaults use spaces around '='. Restrict colon
// spacing to annotations, leaving slices and suite indentation untouched.
func pythonSpacing(n *ts.Node, kind string, gap spaceBetween) {
	switch kind {
	case "assignment", "typed_parameter", "typed_default_parameter", "default_parameter", "keyword_argument":
	default:
		return
	}
	for i, count := uint(1), n.ChildCount(); i+1 < count; i++ {
		token := n.Child(i)
		switch token.Kind() {
		case ":":
			gap(n.Child(i-1), token, "")
			gap(token, n.Child(i+1), " ")
		case "=":
			if kind == "assignment" {
				continue // handled by operatorSpacing
			}
			space := ""
			if kind == "typed_default_parameter" {
				space = " "
			}
			gap(n.Child(i-1), token, space)
			gap(token, n.Child(i+1), space)
		}
	}
}
