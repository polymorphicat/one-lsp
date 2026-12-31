// Package syntax records parser recovery locations, never native tree nodes.
package syntax

import (
	"github.com/polymorphicat/one-lsp/internal/indexcache"
	"github.com/polymorphicat/one-lsp/internal/protocol"
	ts "github.com/tree-sitter/go-tree-sitter"
)

type Problems []protocol.Diagnostic

// Tree-sitter is deliberately permissive and its grammar can lag the compiler.
// Report recovery as a warning, not a compiler verdict.
func Collect(root *ts.Node, span func(*ts.Node) protocol.Range) Problems {
	var out Problems
	var visit func(*ts.Node)
	visit = func(n *ts.Node) {
		if len(out) >= 50 || !n.HasError() && !n.IsMissing() {
			return
		}
		if n.IsMissing() || n.IsError() {
			msg := "Unrecognized syntax"
			if n.IsMissing() {
				msg = "Missing " + n.Kind()
			}
			out = append(out, problem(span(n), msg))
			return
		}
		for i := uint(0); i < n.ChildCount() && len(out) < 50; i++ {
			visit(n.Child(i))
		}
	}
	visit(root)
	return out
}
func problem(span protocol.Range, msg string) protocol.Diagnostic {
	return protocol.Diagnostic{Range: span, Severity: 2, Code: "syntax", Source: "one-lsp", Message: msg}
}
func (p Problems) Save(e *indexcache.Encoder) {
	e.Count(len(p))
	for _, d := range p {
		e.Range(d.Range)
		e.Text(d.Message)
		e.Text(d.Code)
		e.Int(d.Severity)
	}
}
func (p *Problems) Restore(d *indexcache.Decoder) {
	n := d.Count(5)
	if n > 50 {
		d.Reject()
		return
	}
	for range n {
		item := problem(d.Range(), d.Text())
		item.Code = d.Text()
		item.Severity = d.Int()
		*p = append(*p, item)
	}
}
