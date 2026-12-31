package lexical

import (
	"slices"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	ts "github.com/tree-sitter/go-tree-sitter"
)

type csValue struct {
	owner, name, typ         string
	kind                     int
	static, public, internal bool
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
		case "internal":
			v.internal = true
		case "static", "const":
			v.static = true
		}
	}
	b.cs.values = append(b.cs.values, v)
	if kind == 10 {
		if b.cs.locals == nil {
			b.cs.locals = make(map[protocol.Range]string)
		}
		b.cs.locals[b.span(id)] = v.typ
	}
	if !v.static {
		s.put(csInstance+v.name, binding{span: b.span(id)})
	}
}

// Keep the spelling of a receiver, never an inferred cross-file result.
// An edit to a factory signature must be visible without reparsing callers.
type csPath struct {
	typ, scope string
	static     bool
	steps      []csStep
}

type csStep struct {
	name string
	at   protocol.Position
	call bool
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
		path.typ = b.csOwnerName(n.ChildByFieldName("type"), s)
	case "as_expression":
		path.typ = b.csTypeName(n.ChildByFieldName("right"), s)
	case "generic_name":
		path.typ, path.static = b.csOwnerName(n, s), true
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
	case "postfix_unary_expression":
		if strings.HasSuffix(b.text(n), "!") {
			return b.csPath(n.NamedChild(0), s, scope, depth+1)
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
				path.steps = []csStep{{name: b.text(n), at: b.span(n).Start, call: true}}
				return path
			}
		}
		if n.Kind() != "member_access_expression" {
			return csPath{}
		}
		name := n.ChildByFieldName("name")
		if name == nil || name.Kind() != "identifier" && name.Kind() != "generic_name" {
			return csPath{}
		}
		path = b.csPath(n.ChildByFieldName("expression"), s, scope, depth+1)
		step := csStep{name: b.text(name), at: b.span(name).Start, call: call}
		if name.Kind() == "generic_name" {
			step.name = b.text(name.NamedChild(0))
			if !call {
				step.name += csGenericSuffix(name.NamedChild(1))
			}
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

const csStaticContext = "\x00static"

func (b *builder) csForeach(n *ts.Node, s *scope, prefix string) {
	left, right, typ := n.ChildByFieldName("left"), n.ChildByFieldName("right"), n.ChildByFieldName("type")
	b.namespaced(right, s, prefix)
	b.namespaced(typ, s, prefix)
	inner := &scope{parent: s}
	if left != nil && left.Kind() == "identifier" && typ != nil {
		b.define(left, inner, 13, "")
		typName := b.csTypeName(typ, s)
		if typName == "var" {
			typName = b.csCollectionElement(right, s)
			if typName != "" {
				b.reference(typ, binding{module: qualified, name: csTypeUse + strings.TrimSuffix(prefix, ".") + "\x00." + typName})
			}
		}
		if b.cs.locals == nil {
			b.cs.locals = make(map[protocol.Range]string)
		}
		b.cs.locals[b.span(left)] = typName
	}
	b.namespaced(n.ChildByFieldName("body"), inner, prefix)
}

func (b *builder) csCollectionElement(expr *ts.Node, s *scope) string {
	if expr == nil {
		return ""
	}
	name, projection, _ := strings.Cut(b.text(expr), ".")
	local, ok := s.lookup(name)
	if !ok {
		return ""
	}
	typ := strings.TrimPrefix(b.cs.locals[local.span], "System.Collections.Generic.")
	if strings.HasSuffix(typ, "[]") && projection == "" {
		return csElement(typ)
	}
	container, args, ok := strings.Cut(typ, "<")
	if !ok || !strings.HasSuffix(args, ">") {
		return ""
	}
	args = strings.TrimSuffix(args, ">")
	switch container {
	case "Dictionary", "IReadOnlyDictionary", "IDictionary", "SortedDictionary", "System.Collections.Concurrent.ConcurrentDictionary":
		key, value, ok := strings.Cut(args, ",")
		if !ok {
			return ""
		}
		switch projection {
		case "Keys":
			args = key
		case "Values":
			args = value
		default:
			return ""
		}
	case "IEnumerable", "IList", "IReadOnlyList", "List", "ICollection", "IReadOnlyCollection", "HashSet":
		if projection != "" {
			return ""
		}
	default:
		return ""
	}
	if strings.ContainsAny(args, ",<>") {
		return ""
	}
	return strings.TrimSuffix(strings.TrimSpace(args), "?")
}
