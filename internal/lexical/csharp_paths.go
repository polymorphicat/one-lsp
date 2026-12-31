package lexical

import (
	"slices"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	ts "github.com/tree-sitter/go-tree-sitter"
)

type csValue struct {
	owner, name, typ string
	kind             int
	static, public   bool
}

func (b *builder) csDeclareValue(n, id, typ *ts.Node, prefix string, s *scope, kind int) {
	v := csValue{owner: strings.TrimSuffix(prefix, "."), name: b.text(id), typ: b.csTypeName(typ, s), kind: kind}
	v.public = b.cs.types[v.owner].contract
	for i := uint(0); i < n.NamedChildCount(); i++ {
		child := n.NamedChild(i)
		if child.Kind() == "explicit_interface_specifier" {
			return
		}
		if child.Kind() != "modifier" {
			continue
		}
		switch b.text(child) {
		case "public":
			v.public = true
		case "static", "const":
			v.static = true
		}
	}
	b.cs.values = append(b.cs.values, v)
}

// Keep the spelling of a receiver, never an inferred cross-file result.
// An edit to a factory signature must be visible without reparsing callers.
type csPath struct {
	typ, scope string
	static     bool
	steps      []string
}

func (b *builder) csRemember(id, expr *ts.Node, s *scope, prefix string) {
	path := b.csPath(expr, s, strings.TrimSuffix(prefix, "."), 0)
	if path.typ == "" || len(path.steps) > 8 {
		return
	}
	if b.cs.paths == nil {
		b.cs.paths = make(map[protocol.Position]csPath)
	}
	b.cs.paths[b.span(id).End] = path
}

func (b *builder) csPath(n *ts.Node, s *scope, scope string, depth int) csPath {
	if n == nil || depth > 8 {
		return csPath{}
	}
	path := csPath{scope: scope}
	switch n.Kind() {
	case "this":
		path.typ = scope
	case "object_creation_expression", "cast_expression":
		path.typ = b.csTypeName(n.ChildByFieldName("type"), s)
	case "identifier":
		name := b.text(n)
		t, ok := s.lookup(name)
		switch {
		case !ok:
			path.typ, path.static = name, true
		case t.module == qualified:
			path.typ, path.static = t.name, true
		case t.module == "":
			if inferred, ok := b.cs.paths[t.span.End]; ok {
				return inferred
			}
			path.typ = b.cs.locals[t.span]
			if path.typ == "var" {
				return csPath{}
			}
		}
	case "parenthesized_expression":
		return b.csPath(n.NamedChild(0), s, scope, depth+1)
	case "element_access_expression":
		path = b.csPath(n.ChildByFieldName("expression"), s, scope, depth+1)
		if path.static || len(path.steps) != 0 {
			return csPath{}
		}
		path.typ = csElement(path.typ)
	case "invocation_expression", "member_access_expression":
		call := n.Kind() == "invocation_expression"
		if call {
			n = n.ChildByFieldName("function")
			if n == nil {
				return csPath{}
			}
			if n.Kind() == "identifier" {
				// An unqualified call can be defined on another partial declaration.
				path.typ = scope
				path.steps = []string{b.text(n) + "()"}
				return path
			}
		}
		if n.Kind() != "member_access_expression" {
			return csPath{}
		}
		name := n.ChildByFieldName("name")
		if name == nil || name.Kind() != "identifier" {
			return csPath{}
		}
		path = b.csPath(n.ChildByFieldName("expression"), s, scope, depth+1)
		step := b.text(name)
		if call {
			step += "()"
		}
		path.steps = append(slices.Clip(path.steps), step)
	}
	return path
}

// Recognize indexers with a known element type. Arbitrary generic types
// need their own indexer signature, so don't guess their last argument.
func csElement(typ string) string {
	if element, ok := strings.CutSuffix(typ, "[]"); ok {
		return element
	}
	name, args, ok := strings.Cut(strings.TrimPrefix(typ, "System.Collections.Generic."), "<")
	if !ok || !strings.HasSuffix(args, ">") {
		return ""
	}
	args = strings.TrimSuffix(args, ">")
	switch name {
	case "Dictionary", "IDictionary", "IReadOnlyDictionary", "SortedDictionary":
		_, args, ok = strings.Cut(args, ",")
		if !ok {
			return ""
		}
	case "List", "IList", "IReadOnlyList":
	default:
		return ""
	}
	if strings.ContainsAny(args, ",<>") {
		return ""
	}
	return strings.TrimSuffix(strings.TrimSpace(args), "?")
}
