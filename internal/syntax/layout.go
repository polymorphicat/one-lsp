package syntax

import (
	"bytes"
	"strings"

	ts "github.com/tree-sitter/go-tree-sitter"
)

// Recognize operators through the parent syntax. In particular * and < in
// declarators and type arguments must never be treated as binary operators.
func operatorSpacing(n *ts.Node, kind string, gap spaceBetween) {
	binary := false
	switch kind {
	case "arrow_expression_clause":
		// C# keeps the arrow inside a separate clause after the signature.
		if prev := n.PrevSibling(); prev != nil && n.ChildCount() > 1 && n.Child(0).Kind() == "=>" {
			gap(prev, n.Child(0), " ")
			gap(n.Child(0), n.Child(1), " ")
		}
		return
	case "binary_expression", "binary_operator", "comparison_operator", "boolean_operator",
		"infix_expression", "comparison_expression", "additive_expression",
		"multiplicative_expression", "equality_expression", "conjunction_expression", "disjunction_expression":
		binary = true
	case "assignment", "assignment_expression", "augmented_assignment", "augmented_assignment_expression",
		"variable_declarator", "init_declarator", "let_declaration", "property_declaration",
		"val_definition", "var_definition", "function_definition", "function_body", "equals_value_clause",
		"const_declaration", "enhanced_for_statement", "arrow_function", "lambda_expression", "match_arm":
	default:
		return
	}
	var prev *ts.Node
	after := false
	for i, count := uint(0), n.ChildCount(); i < count; i++ {
		current := n.Child(i)
		op := false
		switch current.Kind() {
		case "=", "+=", "-=", "*=", "/=", "%=", "|=", "^=", "&=", ">>=", "<<=", "??=", ".=", "=>", "->":
			op = true
		case ":":
			op = kind == "enhanced_for_statement"
		case "+", "-", "*", "/", "%", "==", "!=", "===", "!==", ">", "<", ">=", "<=", "&&", "||", ">>", "<<", "&", "|", "^", "??", "<=>", "//":
			op = binary
		}
		if prev != nil && (op || after) {
			gap(prev, current, " ")
		}
		prev, after = current, op
	}
}

type layout struct {
	src        []byte
	starts     []int
	unit       string
	keepLabels bool
	// A parent is visited first. Use its corrected column immediately so
	// nested blocks never require a second formatting pass.
	indents map[uint]string
}

func newLayout(src []byte, opts FormatOptions) layout {
	unit := "\t"
	if opts.InsertSpaces && opts.TabSize > 0 && opts.TabSize <= 16 {
		unit = strings.Repeat(" ", opts.TabSize)
	}
	return layout{src: src, unit: unit, indents: make(map[uint]string)}
}

func (l *layout) block(n *ts.Node, kind string, gap spaceBetween, replace func(int, int, string)) {
	switch kind {
	case "block", "class_body", "interface_body", "constructor_body", "compound_statement", "declaration_list",
		"enum_body", "field_declaration_list", "template_body", "function_body", "namespace_definition_body", "trait_body", "impl_item_body":
		l.braced(n, replace, nil)
	case "if_statement", "for_statement", "enhanced_for_statement", "for_range_loop", "foreach_statement", "while_statement",
		"catch_clause", "switch_statement", "switch_expression", "if_expression", "while_expression", "for_expression",
		"function_definition", "class_declaration", "function_declaration", "method_declaration", "function_item",
		"constructor_declaration", "interface_declaration", "object_definition", "class_definition", "trait_definition":
		headerSpacing(n, gap)
	}
}

func headerSpacing(n *ts.Node, gap spaceBetween) {
	var last *ts.Node
	for i, count := uint(0), n.ChildCount(); i < count; i++ {
		child := n.Child(i)
		start := child.StartByte()
		if last != nil && child.EndByte() > start {
			switch child.Kind() {
			case "class_body", "interface_body", "constructor_body", "compound_statement", "block", "template_body", "declaration_list", "function_body":
				gap(last, child, " ")
			case "(", "parenthesized_expression", "condition", "condition_clause":
				switch last.Kind() {
				case "if", "for", "foreach", "while", "switch", "catch":
					gap(last, child, " ")
				}
			}
		}
		last = child
	}
}

func (l *layout) braced(n *ts.Node, replace func(int, int, string), preserve func(*ts.Node) bool) {
	count := n.ChildCount()
	if count < 2 || n.StartPosition().Row == n.EndPosition().Row ||
		n.Child(0).Kind() != "{" || n.Child(count-1).Kind() != "}" {
		return
	}
	if l.starts == nil {
		l.starts = lineStarts(l.src)
	}
	row := n.StartPosition().Row
	base, ok := l.indents[row]
	if !ok {
		prefix := l.src[l.starts[row]:n.StartByte()]
		base = string(prefix[:len(prefix)-len(bytes.TrimLeft(prefix, " \t"))])
	}
	if len(base) > 256 {
		return
	}
	inner := base + l.unit
	for i := uint(1); i < count; i++ {
		child := n.Child(i)
		p := child.StartPosition()
		if p.Row == row || child.IsExtra() || strings.HasPrefix(child.Kind(), "preproc_") {
			continue
		}
		if preserve != nil && preserve(child) {
			continue
		}
		if l.keepLabels && child.Kind() == "labeled_statement" {
			// C goto labels often deliberately sit outside the body indent.
			continue
		}
		start, end := l.starts[p.Row], int(child.StartByte())
		if len(bytes.Trim(l.src[start:end], " \t")) != 0 {
			continue
		}
		want := inner
		if i == count-1 {
			want = base
		}
		l.indents[p.Row] = want
		replace(start, end, want)
	}
}
