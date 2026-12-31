package lexical

import (
	"regexp"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	ts "github.com/tree-sitter/go-tree-sitter"
)

type cppCall struct {
	id                               *ts.Node
	name, owner, explicit, expansion string
	args                             []string
}

func (s cppScope) call(n *ts.Node, depth int) cppCall {
	var call cppCall
	if n == nil || n.Kind() != "call_expression" || depth > 12 {
		return call
	}
	id, args := n.ChildByFieldName("function"), n.ChildByFieldName("arguments")
	if id == nil || args == nil || args.NamedChildCount() > 64 {
		return call
	}
	u := s.local
	switch id.Kind() {
	case "field_expression":
		call.owner = s.infer(id.ChildByFieldName("argument"), depth+1)
		if u.text(id.ChildByFieldName("operator")) == "->" {
			call.owner = strings.TrimSuffix(call.owner, "*")
		}
		if call.owner == "" {
			return cppCall{}
		}
		id = id.ChildByFieldName("field")
	case "template_function":
		t := id.ChildByFieldName("arguments")
		if t == nil || t.NamedChildCount() != 1 || t.EndByte()-t.StartByte() > 512 {
			return cppCall{}
		}
		call.explicit = u.text(t.NamedChild(0))
		id = id.ChildByFieldName("name")
	case "identifier":
	default:
		return call
	}
	if id == nil || args.EndByte()-args.StartByte() > 4096 {
		return cppCall{}
	}
	name := u.text(id)
	if _, local := u.vars[u.locals[u.span(id)]]; local {
		return cppCall{}
	}
	call.id, call.name = id, name
	var raw []string
	for i := uint(0); i < args.NamedChildCount(); i++ {
		arg := args.NamedChild(i)
		if arg.IsExtra() {
			continue
		}
		call.args = append(call.args, s.infer(arg, depth+1))
		raw = append(raw, u.text(arg))
	}
	if macro, ok := s.macro(call.name); ok && call.owner == "" && len(raw) == macro.arity {
		call.name = macro.target
		call.expansion = macro.target + "(" + strings.Join(raw, ", ") + ")"
	}
	return call
}

var cppNumericLiteral = regexp.MustCompile(`^([0-9]+|[0-9]*\.[0-9]+|[0-9]+\.)([eE][-+]?[0-9]+)?([fF]?)$`)

func (s cppScope) infer(n *ts.Node, depth int) string {
	if n == nil || depth > 12 {
		return ""
	}
	// A cyclic initializer or repeated use of an auto variable must not
	// expand recursively once for every occurrence of the same expression.
	cache := s.local.inferred
	if typ, ok := cache[n.Id()]; ok {
		return typ
	}
	cache[n.Id()] = ""
	typ := s.expressionType(n, depth)
	if len(typ) > 512 {
		return ""
	}
	cache[n.Id()] = typ
	return typ
}

func (s cppScope) expressionType(n *ts.Node, depth int) string {
	u := s.local
	switch n.Kind() {
	case "number_literal":
		m := cppNumericLiteral.FindStringSubmatch(u.text(n))
		if m == nil {
			return ""
		}
		if m[3] != "" {
			return "float"
		}
		if m[2] != "" || strings.Contains(m[1], ".") {
			return "double"
		}
		return "int"
	case "true", "false":
		return "bool"
	case "char_literal":
		return "char"
	case "compound_literal_expression":
		return u.text(n.ChildByFieldName("type"))
	case "identifier":
		v := u.vars[u.locals[u.span(n)]]
		if v.typ == "auto" {
			return s.infer(v.value, depth+1)
		}
		return v.typ
	case "unary_expression":
		switch u.text(n.ChildByFieldName("operator")) {
		case "!":
			return "bool"
		case "+", "-":
			return s.infer(n.NamedChild(0), depth+1)
		}
	case "parenthesized_expression":
		return s.infer(n.NamedChild(0), depth+1)
	case "call_expression":
		fn := n.ChildByFieldName("function")
		if fn != nil && (fn.Kind() == "primitive_type" || fn.Kind() == "type_identifier") {
			return u.text(fn)
		}
		if hit, typ := s.resolve(s.call(n, depth+1)); hit != nil {
			return hit.substitute(hit.result, typ)
		}
	}
	return ""
}

// A single free type parameter can appear directly or inside a template
// pattern, e.g. T read(const Value<T>&). Repeated deductions must agree.
func (fn *cppFunction) match(c cppCall) (string, bool) {
	if len(fn.types) != len(c.args) || fn.parameter == "" && c.explicit != "" {
		return "", false
	}
	typ := c.explicit
	for i, pattern := range fn.types {
		arg := c.args[i]
		if arg == "" || pattern == "" {
			return "", false
		}
		if fn.parameter != "" && typ == "" {
			switch {
			case pattern == fn.parameter:
				typ = arg
			case strings.HasSuffix(pattern, "<"+fn.parameter+">"):
				prefix := strings.TrimSuffix(pattern, fn.parameter+">")
				if strings.HasPrefix(arg, prefix) && strings.HasSuffix(arg, ">") {
					typ = strings.TrimSuffix(strings.TrimPrefix(arg, prefix), ">")
				}
			}
		}
		if fn.substitute(pattern, typ) != arg {
			return "", false
		}
	}
	return typ, fn.parameter == "" || typ != ""
}

var cppIdentifier = regexp.MustCompile(`[A-Za-z_][a-zA-Z_0-9]*`)

func (fn *cppFunction) substitute(text, typ string) string {
	if typ == "" || fn.parameter == "" {
		return text
	}
	if text == fn.parameter {
		return typ
	}
	return cppIdentifier.ReplaceAllStringFunc(text, func(id string) string {
		if id == fn.parameter {
			return typ
		}
		return id
	})
}

func (fn *cppFunction) signature(typ string) string {
	name := fn.name
	if typ != "" {
		name += "<" + typ + ">"
	}
	if fn.owner != "" {
		name = fn.owner + "::" + name
	}
	sig := fn.substitute(fn.result, typ) + " " + name + fn.substitute(fn.args, typ)
	if typ != "" {
		return "template <> " + sig
	}
	return sig
}

func (s cppScope) resolve(c cppCall) (*cppFunction, string) {
	if c.id == nil {
		return nil, ""
	}
	var found *cppFunction
	var typ string
	for _, fn := range s.functions(c.owner, c.name) {
		deduced, ok := fn.match(c)
		if !ok {
			continue
		}
		if found != nil {
			return nil, ""
		}
		found, typ = fn, deduced
	}
	return found, typ
}

func (s cppScope) at(at protocol.Position) (*cppFunction, protocol.Range, string) {
	u := s.local
	offset, ok := protocol.Offset(string(u.src), at)
	if !ok || offset >= len(u.src) {
		return nil, protocol.Range{}, ""
	}
	node := u.tree.RootNode().NamedDescendantForByteRange(uint(offset), uint(offset+1))
	for _, fn := range u.funcs[u.text(node)] {
		if fn.loc.Range.Contains(at) {
			return fn, fn.loc.Range, fn.signature("")
		}
	}
	for n := node; n != nil; n = n.Parent() {
		if n.Kind() != "call_expression" {
			continue
		}
		c := s.call(n, 0)
		if c.id == nil || !u.span(c.id).Contains(at) {
			return nil, protocol.Range{}, ""
		}
		span := u.span(c.id)
		if c.expansion != "" {
			return nil, span, c.expansion
		}
		fn, deduced := s.resolve(c)
		if fn == nil {
			return nil, span, ""
		}
		return fn, span, fn.signature(deduced)
	}
	return nil, protocol.Range{}, ""
}
