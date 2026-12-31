package lexical

import (
	"github.com/polymorphicat/one-lsp/internal/protocol"
	ts "github.com/tree-sitter/go-tree-sitter"
)

func (l *luaPass) problem(n *ts.Node, code, message string) {
	if n == nil || l.partial || len(l.problems) >= 50 {
		return
	}
	l.problems = append(l.problems, protocol.Diagnostic{Source: "one-lsp", Code: code, Severity: 1, Range: l.span(n), Message: message})
}

func (l *luaPass) attribute(n *ts.Node, last binding, closed *bool) {
	switch l.text(n.NamedChild(0)) {
	case "close":
		if *closed {
			l.problem(n, "lua.close", "Only one to-be-closed variable is allowed per declaration")
		}
		*closed = true
		fallthrough
	case "const":
		if l.constants == nil {
			l.constants = make(map[protocol.Range]bool)
		}
		l.constants[last.span] = true
	default:
		l.problem(n, "lua.attribute", "Unknown local attribute")
	}
}
