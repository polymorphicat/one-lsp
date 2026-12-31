package jvm

import (
	"slices"
	"strings"
)

// Keep source type parameters separate from value parameter labels. Neither
// caller bindings nor inferred types belong in the shared disk index.
func (b *builder) kotlinTypeParameters(s *symbol, params *node) {
	if params == nil || params.HasError() {
		return
	}
	var names []string
	for i, n := uint(0), params.NamedChildCount(); i < n; i++ {
		v := params.NamedChild(i)
		if v.IsExtra() {
			continue
		}
		id := child(v, "identifier")
		if id == nil || len(names) == 128 {
			return
		}
		names = append(names, b.text(id))
	}
	if len(names) > 0 {
		b.setKotlinTypeParameters(s, names)
	}
}

func (f *file) setKotlinTypeParameters(s *symbol, names []string) {
	if f.kotlinTypeParams == nil {
		f.kotlinTypeParams = make(map[*symbol][]string)
	}
	f.kotlinTypeParams[s] = names
}

// Resolve only scalar type arguments in the caller's scope, preserving
// nullable arguments and abstaining on a shadowed standard name.
func (p *typePass) kotlinScalar(n *node) string {
	raw := p.text(n)
	name := strings.TrimSuffix(raw, "?")
	if literalFamily(strings.TrimPrefix(name, "kotlin.")) == "" {
		return ""
	}
	if !strings.HasPrefix(name, "kotlin.") {
		if len(p.kotlinTypeParams) > 1024 {
			return ""
		}
		at := p.position(n.StartPosition())
		for decl, params := range p.kotlinTypeParams {
			if decl.extent.Contains(at) && slices.Contains(params, name) {
				return ""
			}
		}
		if paths := p.idx.paths(p.file, name); len(paths) != 0 && (len(paths) != 1 || paths[0] != "kotlin."+name) {
			return ""
		}
	}
	return raw
}

type kotlinTypeArguments []string

func (p *typePass) kotlinTypeArguments(n *node) kotlinTypeArguments {
	args := child(n, "type_arguments")
	if args == nil {
		return nil
	}
	types := kotlinTypeArguments{}
	for i, count := uint(0), args.NamedChildCount(); i < count; i++ {
		arg := args.NamedChild(i)
		if arg.IsExtra() {
			continue
		}
		if len(types) == 128 {
			return kotlinTypeArguments{}
		}
		types = append(types, p.kotlinScalar(arg))
	}
	return types
}

func (types kotlinTypeArguments) bind(s *symbol, typ string) string {
	names := s.file.kotlinTypeParams[s]
	slot := slices.Index(names, strings.TrimSuffix(typ, "?"))
	if slot < 0 {
		return typ
	}
	if len(names) != len(types) || types[slot] == "" {
		return ""
	}
	t := types[slot]
	if strings.HasSuffix(typ, "?") && !strings.HasSuffix(t, "?") {
		t += "?"
	}
	return t
}

// tree-sitter-kotlin can parse f<Int>(x) as (f < Int) > (x). Require
// adjacent delimiters, a scalar type and a unique generic declaration.
// Do not mutate the original references during a diagnostic request.
func (p *typePass) kotlinSingleTypeCall(n *node) (*symbol, kotlinTypeArguments, *node) {
	if !p.kotlin || !childToken(n, ">") {
		return nil, nil, nil
	}
	left, right := p.field(n, "left"), p.field(n, "right")
	if left == nil || left.Kind() != "binary_expression" || !childToken(left, "<") ||
		right == nil || right.Kind() != "parenthesized_expression" || right.NamedChildCount() != 1 {
		return nil, nil, nil
	}
	head, arg := p.field(left, "left"), p.field(left, "right")
	if head == nil || arg == nil || head.EndByte()+1 != arg.StartByte() || arg.EndByte()+1 != right.StartByte() {
		return nil, nil, nil
	}
	typ := p.kotlinScalar(arg)
	r := p.expression(head)
	if typ == "" || r == nil || r.arity() >= 0 {
		return nil, nil, nil
	}
	call := *r
	call.arguments = []argument{{}}
	targets := p.idx.resolve(p.file, &call, 0)
	if len(targets) != 1 {
		return nil, nil, nil
	}
	s := targets[0]
	if !s.callable() || s.file.partial || len(s.file.kotlinTypeParams[s]) != 1 || len(s.params) == 0 || s.maxArgs < 0 {
		return nil, nil, nil
	}
	return s, kotlinTypeArguments{typ}, right.NamedChild(0)
}

func (p *typePass) kotlinGenericResult(n *node, r *reference, s *symbol, depth int) string {
	if n.Kind() != "call_expression" || s.file.partial || s.maxArgs < 0 || r.arity() > 128 || depth >= maxDepth {
		return ""
	}
	if explicit := p.kotlinTypeArguments(n); explicit != nil {
		return explicit.bind(s, s.typ)
	}
	order, ok := s.order(r.arguments)
	args := child(n, "value_arguments")
	if !ok || args == nil || s.extension != "" || r.arity() > len(s.params) {
		return ""
	}
	// Infer only from bare occurrences of the result variable. Mixed
	// arguments can have a common supertype or depend on target typing.
	var result string
	flexible := true
	index := 0
	for i, count := uint(0), args.NamedChildCount(); i < count; i++ {
		arg := args.NamedChild(i)
		if arg.IsExtra() {
			continue
		}
		if index >= r.arity() || arg.Kind() != "value_argument" || arg.NamedChildCount() == 0 {
			return ""
		}
		formal := s.params[order.at(index)]
		index++
		if formal != s.typ {
			continue
		}
		value := arg.NamedChild(arg.NamedChildCount() - 1)
		got := p.actual(value, depth+1)
		if literalFamily(got) == "" || result != "" && result != got {
			return ""
		}
		result = got
		flexible = flexible && p.literal(value)
	}
	if index != r.arity() {
		return ""
	}
	// A target type can select Long, Short or Byte for echo(1). This
	// flexibility does not carry over to a variable initialized by the call.
	if result == "Int" && flexible {
		if p.integerCalls == nil {
			p.integerCalls = make(map[uintptr]bool)
		}
		p.integerCalls[n.Id()] = true
	}
	return result
}
