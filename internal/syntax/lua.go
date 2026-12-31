package syntax

import (
	"bytes"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	ts "github.com/tree-sitter/go-tree-sitter"
)

// IncompleteLuaCall handles the common editing state immediately after '('
// or ','. The Lua grammar represents an unfinished argument list as ERROR.
// Complete that expression in a scratch buffer, keeping all prefix offsets.
func IncompleteLuaCall(src []byte, grammar *ts.Language, p protocol.Position) (protocol.Position, int, bool) {
	offset, ok := protocol.Offset(string(src), p)
	if !ok {
		return protocol.Position{}, 0, false
	}
	before := bytes.TrimRight(src[:offset], " \t")
	if len(before) == 0 || (before[len(before)-1] != '(' && before[len(before)-1] != ',') {
		return protocol.Position{}, 0, false
	}
	scratch := make([]byte, offset, offset+4)
	copy(scratch, src[:offset])
	return Call(append(scratch, "nil)"...), grammar, p)
}

// The selected token for a Lua method is only the final field, not the
// receiver. Methods and functions assigned to table fields share one label
// shape. The implicit receiver of a colon call is not a written argument.
func luaSignature(src []byte, id *ts.Node) *Signature {
	name := id
	decl := id.Parent()
	if decl == nil {
		return nil
	}
	if decl.Kind() == "dot_index_expression" || decl.Kind() == "method_index_expression" {
		if id.EndByte() != decl.EndByte() {
			return nil
		}
		name, decl = decl, decl.Parent()
		if decl == nil {
			return nil
		}
	}
	switch decl.Kind() {
	case "function_declaration":
		if n := decl.ChildByFieldName("name"); n == nil || n.StartByte() != name.StartByte() {
			return nil
		}
	case "variable_list":
		expr := decl.NextNamedSibling()
		if decl.NamedChildCount() != 1 || expr == nil || expr.Kind() != "expression_list" || expr.NamedChildCount() != 1 {
			return nil
		}
		decl = expr.NamedChild(0)
	case "field":
		if n := decl.ChildByFieldName("name"); n == nil || n.StartByte() != name.StartByte() {
			return nil
		}
		decl = decl.ChildByFieldName("value")
	default:
		return nil
	}
	if decl == nil || (decl.Kind() != "function_definition" && decl.Kind() != "function_declaration") || decl.ChildCount() == 0 || decl.Child(decl.ChildCount()-1).Kind() != "end" {
		return nil
	}
	p := decl.ChildByFieldName("parameters")
	if p == nil || p.Kind() != "parameters" || p.EndByte()-p.StartByte()+name.EndByte()-name.StartByte() > 4096 {
		return nil
	}
	sig := &Signature{Label: "function " + string(src[name.StartByte():name.EndByte()]) + string(src[p.StartByte():p.EndByte()]), Parameters: []Parameter{}}
	for i, count := uint(0), p.NamedChildCount(); i < count; i++ {
		c := p.NamedChild(i)
		if !c.IsExtra() {
			sig.Parameters = append(sig.Parameters, Parameter{Label: string(src[c.StartByte():c.EndByte()])})
		}
	}
	return sig
}

func (l *layout) lua(n *ts.Node, kind string, gap spaceBetween, replace func(int, int, string)) {
	switch kind {
	case "function_declaration", "function_definition", "if_statement", "elseif_statement", "else_statement", "for_statement", "while_statement", "repeat_statement", "do_statement":
		l.luaBody(n, replace)
		headerSpacing(n, gap)
		return
	case "table_constructor":
		l.braced(n, replace, nil)
	case "field", "assignment_statement", "for_numeric_clause", "variable_list", "expression_list", "binary_expression":
	default:
		return
	}
	for i, count := uint(1), n.ChildCount(); i < count; i++ {
		a, b := n.Child(i-1), n.Child(i)
		switch {
		case b.Kind() == "," || b.Kind() == ";":
			gap(a, b, "")
		case a.Kind() == "," || a.Kind() == ";":
			gap(a, b, " ")
		case a.Kind() == "=" || b.Kind() == "=" || kind == "binary_expression":
			gap(a, b, " ")
		}
	}
}

// A Lua block contains statements only. Its end and else/elseif delimiters
// belong to the parent, which also determines the indentation of each arm.
func (l *layout) luaBody(n *ts.Node, replace func(int, int, string)) {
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
	indent := func(c *ts.Node, want string) {
		p := c.StartPosition()
		if p.Row == start.Row || c.IsExtra() {
			return
		}
		begin, end := int(c.StartByte()-p.Column), int(c.StartByte())
		if len(bytes.Trim(l.src[begin:end], " \t")) != 0 {
			return
		}
		l.indents[p.Row] = want
		replace(begin, end, want)
	}
	for i, count := uint(0), n.ChildCount(); i < count; i++ {
		c := n.Child(i)
		switch c.Kind() {
		case "block":
			for j, num := uint(0), c.NamedChildCount(); j < num; j++ {
				indent(c.NamedChild(j), inner)
			}
		case "elseif_statement", "else_statement", "end", "until":
			indent(c, base)
		}
	}
}
