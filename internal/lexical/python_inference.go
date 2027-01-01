package lexical

import (
	"slices"
	"strings"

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
		if !b.pyConditional(id, result, inner) {
			b.pyPathAt(id, result, inner)
		}
	} else if outer == b.top && b.pyDynamicResult(method, result, inner) {
		outer.put(pyFactory+b.text(id), binding{span: b.span(id)})
	}
}

const (
	pyNarrow       = "\x00python-narrow:"
	pyNarrowFields = "\x00python-guarded-fields"
)

// A write to obj invalidates all guards on obj.field. Ordinary scopes do
// not need to scan their names on every assignment.
func pyInvalidateGuard(s *scope, name string) {
	delete(s.names, pyNarrow+name)
	if _, fields := s.names[pyNarrowFields]; fields {
		prefix := pyNarrow + name + "."
		for key := range s.names {
			if strings.HasPrefix(key, prefix) {
				delete(s.names, key)
			}
		}
	}
}

// A positive isinstance guard narrows a receiver only inside its consequence.
// Do not narrow a disjunction, a custom predicate, or subsequent assignments.
func (b *builder) pyInstanceGuard(n *ts.Node, s *scope) bool {
	cond := n.ChildByFieldName("condition")
	for cond != nil && cond.Kind() == "boolean_operator" && b.text(cond.ChildByFieldName("operator")) == "and" {
		if right := cond.ChildByFieldName("right"); right != nil && strings.Contains(b.text(right), ":=") {
			return false // A later assignment may replace the guarded value.
		}
		cond = cond.ChildByFieldName("left")
	}
	if cond == nil || cond.Kind() != "call" || b.text(cond.ChildByFieldName("function")) != "isinstance" {
		return false
	}
	if _, shadowed := s.lookup("isinstance"); shadowed {
		return false
	}
	args := cond.ChildByFieldName("arguments")
	if args == nil || args.NamedChildCount() != 2 {
		return false
	}
	value := args.NamedChild(0)
	binds := value.Kind() == "named_expression"
	if binds {
		value = value.ChildByFieldName("name")
		if value == nil || value.Kind() != "identifier" {
			return false
		}
	}
	root := value
	if value.Kind() == "attribute" {
		root = value.ChildByFieldName("object")
	}
	if root == nil || root.Kind() != "identifier" || value.EndByte()-value.StartByte() > 256 {
		return false
	}
	typ := args.NamedChild(1)
	if typ.Kind() != "identifier" && typ.Kind() != "attribute" {
		return false
	}
	name := b.text(value)
	if _, ok := s.names[b.text(root)]; !ok && !binds {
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
		_, fields := s.names[pyNarrowFields]
		if value.Kind() == "attribute" {
			s.put(pyNarrowFields, binding{})
		}
		s.put(key, owner)
		b.python(child, s)
		if !fields {
			delete(s.names, pyNarrowFields)
		}
		_, stillValid := s.names[key]
		delete(s.names, key)
		if exists && stillValid {
			s.put(key, previous)
		}
	}
	return true
}

const (
	pyCopyStep  = "\x00copy"
	pySuperStep = "\x00super:"
)

// Names in a function body can resolve to module declarations below the
// function. Wait for the lexical walk to finish, then reject local shadowing.
// Temporary scopes and unresolved call paths never enter the file index.
func (b *builder) pyResolveLate() {
	for span, s := range b.pyLate {
		path, ok := b.pyPaths[span]
		if !ok || path.root.name == "" || path.root.module != "" {
			continue
		}
		name := path.root.name
		if root, bound := s.lookup(name); bound && b.top.names[name] == root {
			path.root = root
			b.pyPaths[span] = path
		} else {
			delete(b.pyPaths, span)
		}
	}
}

// type("Name", (Base,), {}) inherits every ordinary attribute from Base.
// Do not treat type(value), a class namespace with overrides or a shadowed
// function as a transparent subclass.
func (b *builder) pyEmptySubclass(call *ts.Node, s *scope) *ts.Node {
	args := call.ChildByFieldName("arguments")
	if _, shadowed := s.lookup("type"); shadowed || args == nil || args.NamedChildCount() != 3 {
		return nil
	}
	name, bases, attrs := args.NamedChild(0), args.NamedChild(1), args.NamedChild(2)
	if name.Kind() != "string" || bases.Kind() != "tuple" || bases.NamedChildCount() != 1 ||
		attrs.Kind() != "dictionary" || attrs.NamedChildCount() != 0 {
		return nil
	}
	base := bases.NamedChild(0)
	if base.Kind() == "identifier" || base.Kind() == "attribute" {
		return base
	}
	return nil
}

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
		args := fn.ChildByFieldName("parameters")
		if args == nil || args.NamedChildCount() != 1 {
			continue
		}
		if self := pyParameter(args.NamedChild(0)); self != nil {
			b.pyInitializerBody(class, fn, self, s)
		}
	}
}

func (b *builder) pyInitializerBody(class *pyClass, fn, self *ts.Node, s *scope) {
	if block := fn.ChildByFieldName("body"); block != nil {
		for j, count := uint(0), min(block.NamedChildCount(), 512); j < count; j++ {
			b.pyField(class, block.NamedChild(j), s, b.text(self), nil)
		}
	}
}

// unittest invokes setUp before running a test. Only trust this hook if
// the class inherits the standard library's TestCase via its actual bases.
func (q *pyLookup) unittestCase(owner pyDecl) bool {
	if owner.file == nil || owner.file.py == nil || q.budget <= 0 {
		return false
	}
	for _, base := range owner.file.py.classes[owner.span].bases {
		if base.module == "unittest" && (base.name == "TestCase" || base.name == "IsolatedAsyncioTestCase") ||
			base.module == "unittest.case" && base.name == "TestCase" {
			return q.imported(owner.file, "unittest") == nil &&
				(base.module == "unittest" || q.imported(owner.file, base.module) == nil)
		}
		if q.unittestCase(q.resolve(owner.file, base)) {
			return true
		}
	}
	return false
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
	delete(b.py.unions, previous.span)
	prior, hasPath := b.pyPaths[previous.span]
	choices := b.py.choices[previous.span]
	if !hasPath && len(choices) == 0 {
		local, ok := b.py.locals[previous.span]
		if !ok || local.self || local.optional {
			delete(b.py.locals, previous.span)
			return
		}
		// An imported constructor can be represented as a single member,
		// whereas pyPathOf keeps each step. Compare like forms.
		if rhs := n.ChildByFieldName("right"); rhs != nil && rhs.Kind() == "call" {
			if owner, ok := b.pyNamedType(b.text(rhs.ChildByFieldName("function")), s); ok && owner == local.owner {
				return
			}
		}
		prior = pyPath{root: local.owner, steps: []string{"()"}}
	}
	delete(b.py.locals, previous.span)
	rhs := n.ChildByFieldName("right")
	next := b.pyPathOf(rhs, s)
	if hasPath && prior.root == next.root && slices.Equal(prior.steps, next.steps) {
		return
	}
	if len(prior.steps) == 1 && prior.steps[0] == pyGuardStep &&
		b.pyRuntimeFactory(rhs, next.root, s) && b.pyAlternative(n, previous) {
		prior.steps = []string{pyDynamicStep}
		b.pyPaths[previous.span] = prior
		return
	}
	delete(b.pyPaths, previous.span)
	delete(b.py.choices, previous.span)
	if len(choices) == 0 {
		choices = []pyPath{prior}
	}
	b.pyBranchUpdate(n, previous, choices, next)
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

// A with target denotes the result of __enter__, which may differ from
// the manager itself. Keep the call in the path so edits to the manager
// can change the destination without having to reparse the consumer.
func (b *builder) pyContext(n *ts.Node, s *scope) bool {
	value := n.ChildByFieldName("value")
	if value == nil || value.Kind() != "as_pattern" || value.NamedChildCount() != 2 {
		return false
	}
	alias := value.ChildByFieldName("alias")
	if alias == nil || alias.NamedChildCount() != 1 {
		return false
	}
	id := alias.NamedChild(0)
	if id.Kind() != "identifier" {
		return false
	}
	expr := value.NamedChild(0)
	b.python(expr, s)
	path := b.pyPathOf(expr, s)
	enter := "__enter__"
	if clause := n.Parent(); clause != nil && clause.Kind() == "with_clause" {
		if stmt := clause.Parent(); stmt != nil && stmt.ChildCount() > 0 && stmt.Child(0).Kind() == "async" {
			enter = "__aenter__"
		}
	}
	path.steps = slices.Concat([]string{"()", enter}, path.steps)
	if prev, ok := s.names[b.text(id)]; ok && prev.module == "" {
		prior := b.pyPaths[prev.span]
		if prior.root == path.root && slices.Equal(prior.steps, path.steps) {
			if b.pyFlow != nil && b.pyFlow.scope == s {
				b.pyFlowWrite(id, s, nil)
				b.use(id, s, b.text(id), "")
			} else {
				b.reference(id, prev)
			}
			return true
		}
		b.pyTarget(id, s)
		return true
	}
	b.pyTarget(id, s)
	if path.root != (binding{}) && len(path.steps) <= 16 {
		b.setPyPath(id, path)
	}
	return true
}
