package syntax

import ts "github.com/tree-sitter/go-tree-sitter"

// Only collapse an existing separator. The shared gap writer also rejects
// newlines, comments, commas and escaped separators.
func callSeparator(left, right *ts.Node, gap spaceBetween) {
	if left.EndByte() < right.StartByte() {
		gap(left, right, " ")
	}
}

// Haskell also uses apply for types and patterns. Require an expression
// ending a top-level right-hand side, so shortening its separator cannot
// move a subsequent layout-sensitive let, do or where on the same line.
func haskellCallSpacing(n *ts.Node, gap spaceBetween) {
	if n.NamedChildCount() != 2 {
		return
	}
	fn, arg := n.ChildByFieldName("function"), n.ChildByFieldName("argument")
	if fn == nil || arg == nil || fn.Kind() != "variable" && fn.Kind() != "qualified" {
		return
	}
	if fn.Kind() == "qualified" {
		if id := fn.ChildByFieldName("id"); id == nil || id.Kind() != "variable" {
			return
		}
	}
	integer := arg.Kind() == "literal" && arg.NamedChildCount() == 1 && arg.NamedChild(0).Kind() == "integer"
	if arg.Kind() != "variable" && !integer {
		return
	}
	// Permit wrappers such as print (scale 7). Stop at quotes, splices,
	// nested bindings or any sibling to the right of the application.
	for depth := 0; depth < 16; depth++ {
		parent := n.Parent()
		if parent == nil {
			return
		}
		switch parent.Kind() {
		case "declarations":
			if root := parent.Parent(); root != nil && root.Kind() == "haskell" {
				callSeparator(fn, arg, gap)
			}
			return
		case "apply", "parens", "match", "bind", "function":
			if n.NextNamedSibling() != nil {
				return
			}
		default:
			return
		}
		n = parent
	}
}

// Clojure lists can be data. Only visit a top-level call or the final
// expression of a top-level definition. Reader macros, discarded forms,
// metadata and (comment ...) or (quote ...) wrappers stay opaque.
func clojureCallSpacing(src []byte, n *ts.Node, gap spaceBetween) {
	if n.NamedChildCount() != 2 {
		return
	}
	head, arg := n.NamedChild(0), n.NamedChild(1)
	if head.Kind() != "sym_lit" || head.NamedChildCount() != 1 || head.EndByte()-head.StartByte() > 256 ||
		arg.Kind() != "num_lit" && !(arg.Kind() == "sym_lit" && arg.NamedChildCount() == 1) {
		return
	}
	switch head.Utf8Text(src) {
	case "quote", "comment", "var", "ns", "in-ns", "def", "declare", "require", "import", "refer", "use":
		return
	}
	parent := n.Parent()
	if parent != nil && parent.Kind() == "list_lit" && parent.NamedChildCount() >= 3 && n.NextNamedSibling() == nil {
		first := parent.NamedChild(0)
		if first.Kind() != "sym_lit" || first.EndByte()-first.StartByte() > 256 {
			return
		}
		switch first.Utf8Text(src) {
		case "def", "defonce", "defn", "defn-":
			parent = parent.Parent()
		}
	}
	if parent != nil && parent.Kind() == "source" {
		callSeparator(head, arg, gap)
	}
}

// PowerShell stores whitespace as an explicit command_argument_sep. Require
// a simple command name and one scalar, excluding invocation operators,
// parameters, arrays, redirections, splats and the stop-parsing token.
func powerShellCallSpacing(src []byte, n *ts.Node, gap spaceBetween) {
	if n.NamedChildCount() != 2 {
		return
	}
	if pipeline := n.Parent(); pipeline == nil || pipeline.Kind() != "pipeline" || pipeline.NamedChildCount() != 1 {
		return
	}
	name, args := n.NamedChild(0), n.NamedChild(1)
	if name.Kind() != "command_name" || name.EndByte()-name.StartByte() > 256 || args.Kind() != "command_elements" ||
		args.NamedChildCount() != 2 || args.NamedChild(0).Kind() != "command_argument_sep" {
		return
	}
	arg := args.NamedChild(1)
	if arg.Kind() != "array_literal_expression" || arg.ChildCount() != 1 {
		return
	}
	unary := arg.Child(0)
	if unary.Kind() != "unary_expression" || unary.ChildCount() != 1 {
		return
	}
	value := unary.Child(0)
	variable := value.Kind() == "variable" && value.StartByte() < value.EndByte() && src[value.StartByte()] == '$'
	if value.Kind() != "integer_literal" && !variable {
		return
	}
	for _, c := range src[name.StartByte():name.EndByte()] {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
			return
		}
	}
	callSeparator(name, arg, gap)
}
