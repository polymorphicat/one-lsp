package syntax

import (
	"bytes"

	ts "github.com/tree-sitter/go-tree-sitter"
)

// Shell expansions and redirects have their own tokenization rules. Even
// whitespace between tokens can become part of a value or file name.
func shellOpaque(kind string) bool {
	switch kind {
	case "expansion", "arithmetic_expansion", "process_substitution", "subscript", "file_redirect", "array", "concatenation":
		return true
	}
	return false
}

func (l *layout) shell(n *ts.Node, kind string, gap spaceBetween, replace func(int, int, string)) {
	switch kind {
	case "compound_statement":
		l.braced(n, replace, nil)
		return
	case "function_definition":
		headerSpacing(n, gap)
		return
	case "if_statement", "elif_clause", "else_clause", "do_group":
		l.shellBody(n, replace)
	case "command", "declaration_command", "test_command", "unary_expression", "binary_expression",
		"list", "pipeline", "while_statement", "for_statement":
	default:
		return
	}
	// Only collapse existing separators. In particular never split a
	// concatenated word or turn an assignment into separate arguments.
	for i, count := uint(1), n.ChildCount(); i < count; i++ {
		left, right := n.Child(i-1), n.Child(i)
		// An else_clause includes its trailing newline. Its following gap
		// is indentation owned by shellBody, not a word separator.
		if left.EndPosition().Column == 0 || left.EndByte() >= right.StartByte() || right.Kind() == ";" || right.Kind() == "&" {
			continue
		}
		if kind == "command" && n.FieldNameForChild(uint32(i)) != "argument" {
			continue
		}
		gap(left, right, " ")
	}
}

// The shell grammar represents elif and else as children of the if,
// and a loop body as a do_group. Only indent statements after the opener.
// Condition continuations, heredoc text and multiline words stay intact.
func (l *layout) shellBody(n *ts.Node, replace func(int, int, string)) {
	start := n.StartPosition()
	if start.Row == n.EndPosition().Row {
		return
	}
	base, ok := l.indents[start.Row]
	if !ok {
		prefix := l.src[n.StartByte()-start.Column : n.StartByte()]
		base = string(prefix[:len(prefix)-len(bytes.TrimLeft(prefix, " \t"))])
	}
	if len(base) > 256 {
		return
	}
	inner := base + l.unit
	body := false
	for i, count := uint(0), n.ChildCount(); i < count; i++ {
		child := n.Child(i)
		want := base
		switch child.Kind() {
		case "then", "do", "else":
			body = true
		case "fi", "done", "else_clause", "elif_clause":
		default:
			if !body || !child.IsNamed() || child.IsExtra() {
				continue
			}
			want = inner
		}
		p := child.StartPosition()
		if p.Row == start.Row {
			continue
		}
		from, end := child.StartByte()-p.Column, child.StartByte()
		if len(bytes.Trim(l.src[from:end], " \t")) == 0 {
			l.indents[p.Row] = want
			replace(int(from), int(end), want)
		}
	}
}
