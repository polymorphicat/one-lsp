package lexical

import (
	"slices"

	ts "github.com/tree-sitter/go-tree-sitter"
)

// Keep simple, single-exit return paths symbolic. Resolving them later lets a
// property follow a field declared farther down its class or an edited import.
func (b *builder) pyInferReturn(method, id *ts.Node, outer, inner *scope) {
	if b.pyExits != 1 || id == nil || method.HasError() || method.ChildByFieldName("return_type") != nil {
		return
	}
	if p := method.Parent(); p.Kind() == "decorated_definition" {
		if p.NamedChildCount() != 2 {
			return
		}
		switch b.text(p.NamedChild(0)) {
		case "@property", "@cached_property":
		default:
			return
		}
	}
	body := method.ChildByFieldName("body")
	if body == nil || body.NamedChildCount() == 0 {
		return
	}
	last := body.NamedChild(body.NamedChildCount() - 1)
	if last.Kind() != "return_statement" || last.NamedChildCount() != 1 {
		return
	}
	result := last.NamedChild(0)
	if _, isMethod := inner.names[pyMethodOwner]; isMethod {
		b.pyPathAt(id, result, inner)
	} else if outer == b.top && b.pyDynamicResult(method, result, inner) {
		outer.put(pyFactory+b.text(id), binding{span: b.span(id)})
	}
}

const pyNarrow = "\x00python-narrow:"

// A positive isinstance guard narrows a receiver only inside its consequence.
// Do not narrow a disjunction, a custom predicate, or subsequent assignments.
func (b *builder) pyInstanceGuard(n *ts.Node, s *scope) bool {
	cond := n.ChildByFieldName("condition")
	for cond != nil && cond.Kind() == "boolean_operator" && b.text(cond.ChildByFieldName("operator")) == "and" {
		cond = cond.ChildByFieldName("left")
	}
	if cond == nil || cond.Kind() != "call" || b.text(cond.ChildByFieldName("function")) != "isinstance" {
		return false
	}
	if _, shadowed := s.lookup("isinstance"); shadowed {
		return false
	}
	args := cond.ChildByFieldName("arguments")
	if args == nil || args.NamedChildCount() != 2 || args.NamedChild(0).Kind() != "identifier" {
		return false
	}
	typ := args.NamedChild(1)
	if typ.Kind() != "identifier" && typ.Kind() != "attribute" {
		return false
	}
	name := b.text(args.NamedChild(0))
	if _, ok := s.names[name]; !ok {
		return false
	}
	owner := b.pyType(typ, s)
	if owner == (binding{}) {
		return false
	}
	body := n.ChildByFieldName("consequence")
	if body == nil {
		return false
	}
	for i := uint(0); i < n.NamedChildCount(); i++ {
		child := n.NamedChild(i)
		if child.Id() != body.Id() {
			b.python(child, s)
			continue
		}
		key := pyNarrow + name
		previous, exists := s.names[key]
		s.put(key, owner)
		b.python(child, s)
		delete(s.names, key)
		if exists {
			s.put(key, previous)
		}
	}
	return true
}

const pyCopyStep = "\x00copy"

// The standard copy module preserves a value's static type. A local module
// or function of the same name must not enable this rule.
func (b *builder) pyCopyValue(call *ts.Node, s *scope) *ts.Node {
	fn, args := call.ChildByFieldName("function"), call.ChildByFieldName("arguments")
	if fn == nil || args == nil || args.NamedChildCount() != 1 {
		return nil
	}
	var candidate binding
	switch fn.Kind() {
	case "attribute":
		module, ok := s.lookup(b.text(fn.ChildByFieldName("object")))
		if !ok || module.name != "*" {
			return nil
		}
		candidate = binding{module: module.module, name: b.text(fn.ChildByFieldName("attribute"))}
	case "identifier":
		candidate, _ = s.lookup(b.text(fn))
	}
	if candidate.module == "copy" && (candidate.name == "copy" || candidate.name == "deepcopy") {
		return args.NamedChild(0)
	}
	return nil
}

// Only a direct, argument-free call on the receiver in __init__ contributes
// helper fields. Do not infer an instance's shape from every arbitrary method.
func (b *builder) pyInitializer(stmt *ts.Node, self string) string {
	if stmt.Kind() != "expression_statement" || stmt.NamedChildCount() != 1 {
		return ""
	}
	call := stmt.NamedChild(0)
	if call.Kind() != "call" {
		return ""
	}
	fn, args := call.ChildByFieldName("function"), call.ChildByFieldName("arguments")
	if fn == nil || fn.Kind() != "attribute" || args == nil || args.NamedChildCount() != 0 || b.text(fn.ChildByFieldName("object")) != self {
		return ""
	}
	return b.text(fn.ChildByFieldName("attribute"))
}

func (b *builder) pyInitializerFields(class *pyClass, body *ts.Node, s *scope, helpers map[string]bool) {
	for i, end := uint(0), min(body.NamedChildCount(), 1024); i < end; i++ {
		fn := body.NamedChild(i)
		if fn.Kind() != "function_definition" || !helpers[b.text(fn.ChildByFieldName("name"))] {
			continue
		}
		args, block := fn.ChildByFieldName("parameters"), fn.ChildByFieldName("body")
		if args == nil || block == nil || args.NamedChildCount() != 1 {
			continue
		}
		if self := pyParameter(args.NamedChild(0)); self != nil {
			for j, count := uint(0), min(block.NamedChildCount(), 512); j < count; j++ {
				b.pyField(class, block.NamedChild(j), s, b.text(self), nil)
			}
		}
	}
}

func pyOptionalValue(value *ts.Node) *ts.Node {
	for value != nil && value.Kind() == "parenthesized_expression" && value.NamedChildCount() == 1 {
		value = value.NamedChild(0)
	}
	if value != nil && value.Kind() == "conditional_expression" && value.NamedChildCount() == 3 {
		a, b := value.NamedChild(0), value.NamedChild(2)
		if a.Kind() == "none" {
			return b
		}
		if b.Kind() == "none" {
			return a
		}
	}
	return value
}

const (
	pyGuardStep   = "\x00isinstance"
	pyDynamicStep = "\x00dynamic"
	pyFactory     = "\x00dynamic-factory:"
)

// An instance returned through importlib has an unknown concrete type.
// Never invoke the loader or use a module name supplied at runtime.
func (b *builder) pyDynamicResult(method, result *ts.Node, inner *scope) bool {
	if result.Kind() != "call" {
		return false
	}
	fn := result.ChildByFieldName("function")
	if fn == nil || fn.Kind() != "attribute" {
		return false
	}
	obj := fn.ChildByFieldName("object")
	if obj == nil || obj.Kind() != "identifier" {
		return false
	}
	v, found := inner.names[b.text(obj)]
	if !found || v.module != "" {
		return false
	}
	value := b.py.locals[v.span].owner
	if value.module != "importlib" || value.name != "import_module" {
		return false
	}
	// Require a single assignment immediately before the return and a
	// runtime parameter in the import path. A literal path might denote a
	// known, conflicting implementation in this same workspace.
	previous := result.Parent().PrevNamedSibling()
	params := method.ChildByFieldName("parameters")
	if params == nil || previous == nil || previous.Kind() != "expression_statement" || previous.NamedChildCount() != 1 {
		return false
	}
	assign := previous.NamedChild(0)
	if assign.Kind() != "assignment" || b.text(assign.ChildByFieldName("left")) != b.text(obj) {
		return false
	}
	call := assign.ChildByFieldName("right")
	if call == nil || call.Kind() != "call" {
		return false
	}
	args := call.ChildByFieldName("arguments")
	if args == nil || args.NamedChildCount() != 1 {
		return false
	}
	budget := 32
	return b.pyUsesArgument(args.NamedChild(0), params, inner, &budget)
}

func (b *builder) pyUsesArgument(n, params *ts.Node, s *scope, budget *int) bool {
	*budget--
	if n.Kind() == "identifier" {
		ref, ok := s.names[b.text(n)]
		return ok && b.span(params).Contains(ref.span.Start)
	}
	for i := uint(0); *budget > 0 && i < n.NamedChildCount(); i++ {
		if b.pyUsesArgument(n.NamedChild(i), params, s, budget) {
			return true
		}
	}
	return false
}

// Retain a common type across equivalent assignments. For an isinstance
// branch paired with an opaque importlib factory, the known alternative can
// contribute definitions, but it cannot justify an argument type error.
func (b *builder) pyReassign(n *ts.Node, previous binding, s *scope) {
	prior, ok := b.pyPaths[previous.span]
	if !ok {
		return
	}
	rhs := n.ChildByFieldName("right")
	next := b.pyPathOf(rhs, s)
	if prior.root == next.root && slices.Equal(prior.steps, next.steps) {
		return
	}
	if len(prior.steps) == 1 && prior.steps[0] == pyGuardStep &&
		b.pyRuntimeFactory(rhs, next.root, s) && b.pyAlternative(n, previous) {
		prior.steps = []string{pyDynamicStep}
		b.pyPaths[previous.span] = prior
		return
	}
	delete(b.pyPaths, previous.span)
}

func (b *builder) pyRuntimeFactory(call *ts.Node, target binding, s *scope) bool {
	if call == nil || call.Kind() != "call" || target == (binding{}) {
		return false
	}
	fn := call.ChildByFieldName("function")
	if fn == nil || fn.Kind() != "identifier" || b.top.names[pyFactory+b.text(fn)] != target {
		return false
	}
	args := call.ChildByFieldName("arguments")
	if args == nil || args.NamedChildCount() == 0 {
		return false
	}
	// Literal arguments may identify a different concrete module. Only
	// preserve the known branch for calls supplied with local variables.
	for i := uint(0); i < args.NamedChildCount(); i++ {
		arg := args.NamedChild(i)
		if arg.Kind() != "identifier" {
			return false
		}
		if _, local := s.names[b.text(arg)]; !local {
			return false
		}
	}
	return true
}

func (b *builder) pyAlternative(n *ts.Node, previous binding) bool {
	for n = n.Parent(); n != nil; n = n.Parent() {
		switch n.Kind() {
		case "else_clause", "elif_clause":
			if first := n.Parent().ChildByFieldName("consequence"); first != nil && b.span(first).Contains(previous.span.Start) {
				return true
			}
		case "function_definition", "class_definition":
			return false
		}
	}
	return false
}
