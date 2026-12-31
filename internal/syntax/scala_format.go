package syntax

import (
	"bytes"
	ts "github.com/tree-sitter/go-tree-sitter"
	"slices"
)

// Scala operators are named identifiers; only the infix position has
// spaces on both sides. Prefix operators and symbolic method names do not.
func (l *layout) scala(n *ts.Node, kind string, gap spaceBetween, replace func(int, int, string)) {
	switch kind {
	case "block", "template_body":
		l.braced(n, replace, scalaKeepIndent)
	case "infix_expression":
		left, op, right := n.ChildByFieldName("left"), n.ChildByFieldName("operator"), n.ChildByFieldName("right")
		if left != nil && op != nil && right != nil {
			gap(left, op, " ")
			gap(op, right, " ")
		}
	case "parenthesized_expression":
		listSpacing(n, gap)
	case "function_definition":
		// operatorSpacing already covers the gap between '=' and '{'.
		// The old procedure syntax can also have a block without '='.
		if body := n.ChildByFieldName("body"); body != nil && body.Kind() == "block" {
			if prev := body.PrevSibling(); prev != nil && prev.Kind() != "=" {
				gap(prev, body, " ")
			}
		}
	case "class_definition", "object_definition", "trait_definition", "enum_definition":
		// A Scala 3 template can start with ':' instead of '{'.
		if body := n.ChildByFieldName("body"); body != nil && body.ChildCount() > 0 && body.Child(0).Kind() == "{" {
			if prev := body.PrevSibling(); prev != nil {
				gap(prev, body, " ")
			}
		}
	default:
		l.block(n, kind, gap, replace)
	}
}

// Moving just the first line of an indentation-based definition inside
// braces can turn its body into a sibling. Keep multiline statements in
// place unless their body is itself enclosed in braces.
func scalaKeepIndent(n *ts.Node) bool {
	if n.StartPosition().Row == n.EndPosition().Row {
		return false
	}
	body := n.ChildByFieldName("body")
	return body == nil || body.ChildCount() == 0 || body.Child(0).Kind() != "{"
}

// Scala 3 can use significant indentation even inside braces. Changing a
// block's indent width can detach a continuation from its declaration. If
// this happens keep just inline spacing, and verify that subset as well.
func scalaSafeChanges(src []byte, grammar *ts.Language, changes []spacingChange) []spacingChange {
	if len(src) > 1<<20 {
		return nil
	}
	var original string
	withTree(src, grammar, func(t *ts.Tree) { original = t.RootNode().ToSexp() })
	safe := func(edits []spacingChange) bool {
		var out bytes.Buffer
		last := 0
		for _, e := range edits {
			out.Write(src[last:e.start])
			out.WriteString(e.want)
			last = e.end
		}
		out.Write(src[last:])
		ok := false
		withTree(out.Bytes(), grammar, func(t *ts.Tree) {
			ok = !t.RootNode().HasError() && original == t.RootNode().ToSexp()
		})
		return ok
	}
	if safe(changes) {
		return changes
	}
	inline := slices.DeleteFunc(changes, func(e spacingChange) bool { return e.start == 0 || src[e.start-1] == '\n' })
	if len(inline) > 0 && len(inline) < len(changes) && safe(inline) {
		return inline
	}
	return nil
}
