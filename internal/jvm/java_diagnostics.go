package jvm

import "slices"

// Diagnostics must not confuse a user class named Integer or a type
// parameter named String with a java.lang scalar.
func (p *typePass) javaScalar(f *file, at Position, name string) string {
	if f.partial {
		return ""
	}
	switch name {
	case "boolean", "byte", "short", "int", "long", "float", "double", "char":
		return simpleType(name)
	}
	if literalFamily(simpleType(name)) == "" || f.javaTypeVariable(at, name) {
		return ""
	}
	switch t := p.idx.parameterType(f, name); t {
	case "java.lang.Boolean", "java.lang.Byte", "java.lang.Short", "java.lang.Integer",
		"java.lang.Long", "java.lang.Float", "java.lang.Double", "java.lang.Character", "java.lang.String":
		return simpleType(t)
	}
	return ""
}

func (p *typePass) javaDeclaredScalar(s *symbol, name string) string {
	return p.javaScalar(s.file, s.selection.Start, name)
}

func (p *typePass) javaSourceType(n *node, r *reference, s *symbol, depth int, unique bool) string {
	if s.javaMethod() && (s.resultParam > 0 || slices.Contains(s.file.javaGenerics[s].params, s.typ)) {
		if !unique || s.file.partial || n.Kind() != "method_invocation" || depth >= maxDepth {
			return ""
		}
		if s.resultParam > 0 {
			return p.idx.javaGenericResult(p.file, r, s, depth, p.javaDeclaredScalar)
		}
		return p.javaMethodResult(n, s, depth)
	}
	if literalFamily(simpleType(s.typ)) != "" {
		return p.javaDeclaredScalar(s, s.typ)
	}
	return s.typ
}

// Explicit arguments are written in the caller's scope. Preserve their
// Java spelling for diagnostics, including boxed types which accept null.
type javaTypeArguments []string

func (p *typePass) javaTypeArguments(n *node) javaTypeArguments {
	args := child(n, "type_arguments")
	if args == nil {
		return nil
	}
	types := javaTypeArguments{}
	for i, count := uint(0), args.NamedChildCount(); i < count; i++ {
		arg := args.NamedChild(i)
		if arg.IsExtra() {
			continue
		}
		if len(types) == 128 {
			return javaTypeArguments{}
		}
		name := p.text(arg)
		if p.javaScalar(p.file, p.position(arg.StartPosition()), name) == "" {
			name = ""
		}
		types = append(types, name)
	}
	return types
}

// The boolean distinguishes a method type variable from a declared type.
// An unbound variable must not fall through to a same-named class.
func (types javaTypeArguments) bind(s *symbol, name string) (string, bool) {
	params := s.file.javaGenerics[s].params
	i := slices.Index(params, name)
	if i < 0 {
		return name, false
	}
	if len(params) != len(types) {
		return "", true
	}
	return types[i], true
}

// Infer only a bare method type variable. All parameters supplying that
// variable must agree on a scalar. Mixing types can infer a common supertype
// or depend on target typing, neither of which is safe to approximate here.
func (p *typePass) javaMethodResult(n *node, s *symbol, depth int) string {
	if explicit := p.javaTypeArguments(n); explicit != nil {
		name, _ := explicit.bind(s, s.typ)
		return name
	}
	args := p.field(n, "arguments")
	if args == nil || s.maxArgs <= 0 || s.maxArgs > 128 || len(s.params) != s.maxArgs {
		return ""
	}
	var result string
	index := 0
	for i := uint(0); i < args.NamedChildCount(); i++ {
		arg := args.NamedChild(i)
		if arg.IsExtra() {
			continue
		}
		if index >= len(s.params) {
			return ""
		}
		param := s.params[index]
		index++
		if param != s.typ {
			continue
		}
		got := p.actual(arg, depth+1)
		if literalFamily(got) == "" || result != "" && result != got {
			return ""
		}
		result = got
	}
	if index != len(s.params) {
		return ""
	}
	return result
}

// Resolve the original Java declaration before normalization erases the
// primitive/boxed distinction. Leave inferred and cross-language targets to
// the shared, conservative assignment check.
func (p *typePass) javaReassignment(left, right *node) bool {
	r := p.expression(left)
	if r == nil || right == nil {
		return false
	}
	hits := p.idx.resolve(p.file, r, 0)
	if len(hits) != 1 {
		return false
	}
	s := hits[0]
	if s.file.kotlin || s.file.scala || s.file.archive != "" ||
		(s.kind != variable && s.kind != field) || p.javaDeclaredScalar(s, s.typ) == "" {
		return false
	}
	if got := p.actual(right, 0); p.javaMismatch(s.typ, got, right) {
		p.report("assignment", s.typ, got, right)
	}
	return true
}
