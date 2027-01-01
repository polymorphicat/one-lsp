package lexical

import (
	ts "github.com/tree-sitter/go-tree-sitter"
)

func (b *builder) python(n *ts.Node, s *scope) {
	if n == nil {
		return
	}
	nodeKind := n.Kind()
	if f := b.pyFlow; f != nil && f.scope == s {
		switch nodeKind {
		case "match_statement", "try_statement":
			f.suspended++
			defer func() { f.suspended-- }()
		case "if_statement", "elif_clause":
			if nodeKind == "if_statement" {
				b.pyStep(s, pyIf)
				defer b.pyStep(s, pyEnd)
			} else {
				b.pyStep(s, pyElif)
			}
			if condition := n.ChildByFieldName("condition"); condition != nil {
				switch condition.Kind() {
				case "true":
					b.pyStep(s, pyAlways)
				case "false":
					b.pyStep(s, pyExit)
				}
			}
		case "else_clause":
			if n.Parent().Kind() == "if_statement" {
				b.pyStep(s, pyElse)
			}
		case "call":
			if len(f.mutable) != 0 {
				defer b.pyStep(s, pyCall)
			}
		case "return_statement":
			defer b.pyStep(s, pyExit)
		case "with_statement":
			b.pyStep(s, pyWith)
			defer b.pyStep(s, pyEnd)
		case "raise_statement":
			defer b.pyStep(s, pyRaise)
		case "break_statement":
			b.pyStep(s, pyBreak)
		case "continue_statement":
			b.pyStep(s, pyContinue)
		case "global_statement", "nonlocal_statement":
			directive := pyNonlocal
			if nodeKind == "global_statement" {
				directive = pyGlobal
			}
			for i := uint(0); i < n.NamedChildCount(); i++ {
				id := n.NamedChild(i)
				if id.Kind() != "identifier" {
					continue
				}
				name := b.text(id)
				if prior, bound := s.names[name]; b.guard != nil && bound && prior.module != directive {
					b.guard.duplicate = true
				}
				s.put(name, binding{module: directive})
				for outer := f.outer; outer != nil; outer = outer.outer {
					outer.escape(name)
				}
			}
		case "delete_statement":
			for i := uint(0); i < n.NamedChildCount(); i++ {
				b.pyFlowWrite(n.NamedChild(i), s, nil)
			}
		case "augmented_assignment":
			b.pyFlowWrite(n.ChildByFieldName("left"), s, nil)
		}
	}
	switch nodeKind {
	case "import_from_statement", "import_statement":
		module := n.ChildByFieldName("module_name")
		spec := b.text(module)
		if module != nil {
			b.module(module, spec)
		}
		for i := uint(0); i < n.NamedChildCount(); i++ {
			c := n.NamedChild(i)
			if c.Kind() == "wildcard_import" && s == b.top {
				b.py.stars = append(b.py.stars, pyStar{module: spec, at: b.span(c).Start})
				continue
			}
			if module != nil && c.Id() == module.Id() || (c.Kind() != "aliased_import" && c.Kind() != "dotted_name") {
				continue
			}
			id, original := named(c)
			if id == nil {
				continue
			}
			name := b.text(id)
			if original != nil {
				name = b.text(original)
			}
			target := binding{module: spec, name: name}
			if module == nil {
				target = binding{module: name, name: "*"}
				b.module(nil, name)
			} else {
				// A from-import may denote a child module in a namespace package.
				b.module(nil, pythonChild(spec, name))
			}
			target.span = b.span(id)
			b.alias(s, id, original, target)
			if s == b.top {
				key := b.text(id)
				if prior, ok := b.exports[key]; ok && module != nil {
					b.pyFallbackImport(n, prior, target.span)
				}
				b.exports[key] = target
				if b.text(id) == "__all__" {
					b.py.all = &pyExports{}
					if target.name == "__all__" {
						b.py.all = &pyExports{names: make(map[string]bool), sources: []binding{target}}
					}
				}
			}
		}
		return
	case "function_definition", "class_definition":
		b.pythonSignature(n, s)
		name := n.ChildByFieldName("name")
		kind := 12
		if n.Kind() == "class_definition" {
			kind = 5
		}
		exp := ""
		if s == b.top {
			exp = b.text(name)
		}
		b.define(name, s, kind, exp)
		if name != nil {
			if kind == 5 {
				b.pythonClass(n, name, s)
			} else if s == b.top && n.ChildByFieldName("return_type") != nil {
				b.py.returns[b.span(name)] = b.pyType(n.ChildByFieldName("return_type"), s)
			}
		}
		// A completion only needs the lexical scopes enclosing its cursor.
		// Class members and function return types were collected above.
		if b.pyCursor != nil {
			span := b.span(n)
			if !span.Contains(*b.pyCursor) && span.End != *b.pyCursor {
				return
			}
		}
		inner := &scope{parent: s}
		if kind == 5 && name != nil {
			inner.put(pyClassScope, binding{span: b.span(name)})
		} else if owner, method := s.names[pyClassScope]; method {
			// A bare name in a method does not resolve against the class
			// dictionary. Only its defaults and annotations do.
			if p := n.ChildByFieldName("parameters"); p != nil && p.NamedChildCount() != 0 {
				if self := pyParameter(p.NamedChild(0)); self != nil && b.py.locals[b.span(self)].owner == owner {
					inner.put(pyMethodOwner, owner)
				}
			}
		}
		b.python(n.ChildByFieldName("parameters"), inner)
		for inner.parent != nil {
			if _, class := inner.parent.names[pyClassScope]; !class {
				break
			}
			inner.parent = inner.parent.parent
		}
		b.python(n.ChildByFieldName("superclasses"), s)
		b.python(n.ChildByFieldName("return_type"), s)
		previous, exits := b.pyReturn, b.pyExits
		b.pyReturn, b.pyExits = pyHint{}, 0
		if b.pyCursor == nil && n.Parent().Kind() != "decorated_definition" {
			b.pyReturn = b.pyHint(n.ChildByFieldName("return_type"), s)
		}
		if kind == 12 {
			b.pyFunctionBody(n.ChildByFieldName("body"), inner)
			b.pyInferReturn(n, name, s, inner)
		} else {
			b.python(n.ChildByFieldName("body"), inner)
		}
		b.pyReturn, b.pyExits = previous, exits
		return
	case "lambda":
		inner := &scope{parent: s}
		b.python(n.ChildByFieldName("parameters"), inner)
		b.python(n.ChildByFieldName("body"), inner)
		return
	case "parameters", "lambda_parameters":
		for i := uint(0); i < n.NamedChildCount(); i++ {
			c := n.NamedChild(i)
			id := c.ChildByFieldName("name")
			if id == nil {
				id = c
				if id.Kind() != "identifier" {
					id = c.NamedChild(0)
				}
			}
			if id != nil && id.Kind() == "identifier" {
				b.define(id, s, 13, "")
				if typ := c.ChildByFieldName("type"); typ != nil {
					b.pythonLocal(id, typ, nil, s.parent)
				} else if value := c.ChildByFieldName("value"); value != nil {
					b.pyPathAt(id, value, s.parent)
				}
			}
			b.python(c.ChildByFieldName("type"), s.parent)
			b.python(c.ChildByFieldName("value"), s.parent)
		}
		return
	case "yield":
		// A generator has no simple value return path.
		b.pyExits++
	case "return_statement":
		b.pyExits++
		if !n.HasError() {
			b.pyCheckLiteral(b.pyReturn, n.NamedChild(0), true)
		}
	case "with_item":
		if b.pyContext(n, s) {
			return
		}
	case "for_statement", "while_statement":
		// Evaluate the for iterable once. A while condition sees the
		// back edge as well as the values entering the first iteration.
		b.python(n.ChildByFieldName("right"), s)
		b.pyStep(s, pyLoop)
		cond := n.ChildByFieldName("condition")
		b.python(cond, s)
		if cond != nil && cond.Kind() == "false" {
			b.pyStep(s, pyExit)
		}
		b.pyTarget(n.ChildByFieldName("left"), s)
		b.python(n.ChildByFieldName("body"), s)
		b.pyStep(s, pyLoopEnd)
		if cond != nil && cond.Kind() == "true" {
			b.pyStep(s, pyExit)
		}
		b.python(n.ChildByFieldName("alternative"), s)
		b.pyStep(s, pyEnd)
		return
	case "list_comprehension", "set_comprehension", "dictionary_comprehension", "generator_expression":
		b.pyComprehension(n, s)
		return
	case "named_expression":
		// Assignment expressions evaluate their value before binding the name.
		b.python(n.ChildByFieldName("value"), s)
		b.pyTarget(n.ChildByFieldName("name"), s)
		return
	case "augmented_assignment":
		if s == b.top && b.text(n.ChildByFieldName("left")) == "__all__" {
			if b.text(n.ChildByFieldName("operator")) == "+=" {
				b.pyAll(n.ChildByFieldName("right"), true)
			} else {
				b.py.all = &pyExports{}
			}
		}
	case "assignment":
		id := n.ChildByFieldName("left")
		if id != nil && id.Kind() != "identifier" {
			b.pyTarget(id, s)
			rhs := n.ChildByFieldName("right")
			b.python(rhs, s)
			if id.Kind() == "attribute" && rhs != nil && rhs.Kind() == "identifier" {
				if imp, ok := s.names[b.text(rhs)]; ok && imp.module != "" && imp.module != ambiguous {
					b.setPyPath(rhs, pyPath{root: imp})
				}
			}
			b.python(n.ChildByFieldName("type"), s)
			return
		}
		if id != nil {
			// A guarded value is still the old value on the right of x = x.f().
			rhs := n.ChildByFieldName("right")
			previous, bound := s.names[b.text(id)]
			if pyRedirect(previous) {
				b.python(rhs, s)
				b.pyFlowWrite(id, s, n)
				b.use(id, s, b.text(id), "")
				return
			}
			readScope := s
			if previous.module != "" {
				// Uses are normally bound at the end of the walk. Keep the
				// imported name visible in the expression that replaces it.
				readScope = &scope{parent: s}
				readScope.put(b.text(id), previous)
			}
			b.python(rhs, readScope)
			b.pyFlowWrite(id, s, n)
			pyInvalidateGuard(s, b.text(id))
			if s == b.top {
				delete(s.names, pyFactory+b.text(id))
				if b.text(id) == "__all__" {
					b.pyAll(n.ChildByFieldName("right"), false)
				}
			}
			if b.pyCursor == nil && !n.HasError() {
				b.pyCheckLiteral(b.pyHint(n.ChildByFieldName("type"), s), n.ChildByFieldName("right"), false)
			}
			exp := ""
			if s == b.top {
				exp = b.text(id)
			}
			// Assignment can replace a previously imported alias with a local.
			if !bound || previous.module != "" {
				b.define(id, s, 13, exp)
				typ := n.ChildByFieldName("type")
				b.pythonLocal(id, typ, rhs, readScope)
				if typ == nil && !b.pyConditional(id, rhs, readScope) {
					if _, typed := b.py.locals[b.span(id)]; !typed || b.pyCursor != nil {
						b.pyPathAt(id, rhs, readScope)
					}
				}
			} else {
				// A reassignment may change the receiver. Do not keep the
				// original inferred type for later member requests.
				b.pyReassign(n, previous, s)
				b.use(id, s, b.text(id), "")
			}
			b.python(n.ChildByFieldName("type"), s)
			return
		}
	case "call":
		b.pythonCall(n)
	case "if_statement":
		b.pythonGuard(n, s)
		if b.pyInstanceGuard(n, s) {
			return
		}
	case "attribute":
		obj, prop := n.ChildByFieldName("object"), n.ChildByFieldName("attribute")
		b.python(obj, s)
		if obj != nil && obj.Kind() != "identifier" {
			b.pyPathAt(prop, obj, s)
		} else if typ, ok := s.names[pyNarrow+b.text(obj)]; ok {
			b.setPyPath(prop, pyPath{root: typ, steps: []string{"()"}})
		}
		b.use(prop, s, b.text(obj), b.text(prop))
		return
	case "identifier":
		b.use(n, s, b.text(n), "")
		return
	case "keyword_argument":
		b.python(n.ChildByFieldName("value"), s)
		return
	}
	for i := uint(0); i < n.NamedChildCount(); i++ {
		b.python(n.NamedChild(i), s)
	}
}

// Loop variables and unpacking targets are local bindings, even when their
// spelling also names an imported function. Attribute writes still need to
// resolve their receiver instead of introducing another local.
func (b *builder) pyTarget(n *ts.Node, s *scope) {
	if n == nil {
		return
	}
	switch n.Kind() {
	case "identifier":
		b.pyFlowWrite(n, s, nil)
		name := b.text(n)
		pyInvalidateGuard(s, name)
		if pyRedirect(s.names[name]) {
			b.use(n, s, name, "")
			return
		}
		if prior, exists := s.names[name]; exists && prior.module == "" {
			delete(b.py.locals, prior.span)
			delete(b.py.unions, prior.span)
			delete(b.pyPaths, prior.span)
			delete(b.py.choices, prior.span)
			if b.pyFlow != nil && b.pyFlow.scope == s {
				b.use(n, s, name, "")
			} else {
				b.reference(n, prior)
			}
			return
		}
		export := ""
		if s == b.top {
			export = name
		}
		b.define(n, s, 13, export)
	case "attribute":
		if _, guarded := s.names[pyNarrowFields]; guarded {
			pyInvalidateGuard(s, b.text(n))
		}
		b.python(n, s)
	case "pattern_list", "list_pattern", "tuple_pattern", "list_splat_pattern":
		for i := uint(0); i < n.NamedChildCount(); i++ {
			b.pyTarget(n.NamedChild(i), s)
		}
	default:
		b.python(n, s)
	}
}

// In a comprehension only the first iterable is evaluated in the enclosing
// scope. Each subsequent clause sees preceding targets, which do not leak.
func (b *builder) pyComprehension(n *ts.Node, outer *scope) {
	s := outer
	for i := uint(0); i < n.NamedChildCount(); i++ {
		clause := n.NamedChild(i)
		switch clause.Kind() {
		case "for_in_clause":
			b.python(clause.ChildByFieldName("right"), s)
			if _, class := s.names[pyClassScope]; class {
				s = s.parent
			}
			s = &scope{parent: s}
			if n.Kind() != "generator_expression" {
				s.put(pyImmediate, binding{})
			}
			b.pyTarget(clause.ChildByFieldName("left"), s)
		case "if_clause":
			b.python(clause, s)
		}
	}
	b.python(n.ChildByFieldName("body"), s)
}
