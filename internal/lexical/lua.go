package lexical

import (
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	ts "github.com/tree-sitter/go-tree-sitter"
)

// Lua locals take effect after the entire initializer. Resolve reads at the
// point of use rather than in the file-wide deferred pass. Tables and lexical
// scopes are transient; only declarations, references and import paths survive.
type luaPass struct {
	*builder
	values     map[protocol.Range]*luaValue
	constants  map[protocol.Range]bool
	loops      int
	variadic   bool
	depth      int
	deferred   int
	guarded    int
	installed  map[string]binding
	captures   []luaCapture
	forwarded  []protocol.Range
	installing *luaInitializer
	reassigned map[protocol.Range]bool
	factories  map[*luaValue]map[string]luaFactoryField

	topMethods      map[protocol.Range]bool
	registryChanged bool
	writtenImports  map[string]bool
	flags           map[protocol.Range]string
}

type luaValue struct {
	table  *scope
	global string
	// A table's first binding names it. A later alias keeps that identity.
	anchor   protocol.Range
	literal  protocol.Range
	base     *luaValue
	instance bool
	each     binding
	integer  uint64
	// An imported factory assigned to the global table may be extended by
	// the same module in a subsequent initializer in this block.
	assigned    *scope
	initializer string
	// A relative require or a documented global. The name is a member path.
	link   binding
	result *luaValue
	kind   string
}

func (b *builder) lua(root *ts.Node) {
	l := luaPass{builder: b, values: make(map[protocol.Range]*luaValue), variadic: true}
	b.file.lua = newLuaFile()
	value := l.block(root, b.top)
	l.finishCaptures(root)
	l.navigation(value)
	l.export(value)
	l.alternateModule(root, value)
	l.finishDictionaries(root)
}

func (l *luaPass) block(n *ts.Node, s *scope) *luaValue {
	if n == nil {
		return nil
	}
	var result *luaValue
	for i, count := uint(0), n.NamedChildCount(); i < count; i++ {
		c := n.NamedChild(i)
		v := l.visit(c, s)
		if c.Kind() == "return_statement" {
			result = v
		}
	}
	return result
}

func (l *luaPass) visit(n *ts.Node, s *scope) *luaValue {
	if n == nil || n.IsExtra() && !n.IsError() || l.depth > 192 {
		return nil
	}
	l.depth++
	defer func() { l.depth-- }()
	switch n.Kind() {
	case "if_statement":
		l.guarded++
		defer func() { l.guarded-- }()
		l.documentedChoice(n, s)
		l.block(n, s)
	case "variable_declaration":
		l.assign(n.NamedChild(0), s, true)
	case "assignment_statement":
		l.assign(n, s, false)
	case "function_declaration":
		if n.Child(0) != nil && n.Child(0).Kind() == "local" {
			l.deferred++
			defer func() { l.deferred-- }()
		}
		l.method(n, s)
	case "function_definition":
		if p := n.Parent(); p != nil && p.Kind() == "arguments" {
			l.deferred++
			defer func() { l.deferred-- }()
		}
		return l.function(n, s, nil)
	case "identifier":
		return l.read(n, s)
	case "binary_expression":
		// The default in "value or fallback" often names a concrete module.
		// Preserve it only when the left side has no static identity.
		left := l.visit(n.ChildByFieldName("left"), s)
		right := l.visit(n.ChildByFieldName("right"), s)
		if op := n.ChildByFieldName("operator"); op != nil && op.Kind() == "or" && (left == nil || left.kind == "globalFactory") {
			return right
		}
	case "table_constructor":
		return l.table(n, s)
	case "dot_index_expression", "method_index_expression", "bracket_index_expression":
		if n.Kind() == "bracket_index_expression" {
			if key := n.ChildByFieldName("field"); key != nil && key.Kind() == "dot_index_expression" {
				return l.dictionaryRead(n, key, s)
			}
		}
		obj, key := l.selector(n, s)
		return l.member(obj, key, s)
	case "function_call":
		return l.call(n, s)
	case "return_statement", "expression_list", "parenthesized_expression":
		var first *luaValue
		seen := false
		for i, count := uint(0), n.NamedChildCount(); i < count; i++ {
			child := n.NamedChild(i)
			if child.IsExtra() {
				continue
			}
			v := l.visit(child, s)
			if !seen {
				first, seen = v, true
			}
		}
		return first
	case "for_statement", "while_statement", "repeat_statement":
		l.loop(n, s)
	case "break_statement":
		if l.loops == 0 {
			l.problem(n, "lua.break", "break outside a loop")
		}
	case "vararg_expression":
		if !l.variadic {
			l.problem(n, "lua.vararg", "Cannot use ... outside a variadic function")
		}
	case "block":
		l.block(n, &scope{parent: s})
	case "number":
		if integer, ok := luaInteger(l.text(n)); ok {
			return &luaValue{kind: "integer", integer: integer}
		}
		return &luaValue{kind: "number"}
	case "string", "nil", "true", "false":
		return &luaValue{kind: n.Kind()}
	case "goto_statement", "label_statement", "attribute":
		// Labels have a separate namespace.
	default:
		l.block(n, s)
	}
	return nil
}

func (l *luaPass) local(s *scope, id *ts.Node, v *luaValue, kind int) binding {
	span := l.span(id)
	to := binding{span: span}
	name := l.text(id)
	l.declareBinding(s, name, span, to)
	l.reference(id, to)
	if v != nil && (v.table != nil || v.kind == "function" || v.importedResult()) && v.anchor == (protocol.Range{}) {
		v.anchor = span
	}
	l.values[span] = v
	if s == l.top || kind == 6 || kind == 12 {
		l.outline = append(l.outline, symbol{name, kind, span})
	}
	return to
}

func (l *luaPass) read(id *ts.Node, s *scope) *luaValue {
	l.offer(id, s, binding{})
	name := l.text(id)
	if to, ok := s.lookup(name); ok {
		if to.module != ambiguous {
			l.reference(id, to)
		}
		return l.values[to.span]
	}
	if _, rebound := s.lookup("_ENV"); rebound {
		return nil
	}
	// Global names are only linked to a matching declared/documented namespace.
	link := binding{module: qualified, name: name}
	l.reference(id, link)
	if name == "_G" {
		// A lexical _G took the local branch above. Only the unshadowed
		// environment table shares its member paths with bare globals.
		link.name = ""
	}
	return &luaValue{link: link}
}

func (l *luaPass) assign(n *ts.Node, s *scope, local bool) {
	if n == nil {
		return
	}
	vars := n
	var rhs []*luaValue
	if n.Kind() == "assignment_statement" {
		vars = n.NamedChild(0)
		for i, count := uint(1), n.NamedChildCount(); i < count; i++ {
			exprs := n.NamedChild(i)
			if exprs.Kind() != "expression_list" {
				continue
			}
			for j, size := uint(0), exprs.NamedChildCount(); j < size; j++ {
				c := exprs.NamedChild(j)
				if !c.IsExtra() {
					rhs = append(rhs, l.visit(c, s))
				}
			}
		}
	}
	if vars == nil || vars.Kind() != "variable_list" {
		return
	}
	var last binding
	var closed bool
	for i, j, count := uint(0), 0, vars.NamedChildCount(); i < count; i++ {
		id := vars.NamedChild(i)
		if id.IsExtra() {
			continue
		}
		if id.Kind() == "attribute" {
			l.attribute(id, last, &closed)
			continue
		}
		var v *luaValue
		if j < len(rhs) {
			v = rhs[j]
		}
		j++
		if id.Kind() != "identifier" {
			obj, key := l.selector(id, s)
			if obj != nil && obj.link.module == qualified && obj.link.name == "" && key != nil && v != nil {
				v = l.globalValue(s, l.text(key), v)
			}
			if !l.lazyPatch(s, n, id, key, obj, v) && !l.factoryField(n, s, obj, key, v) {
				l.setField(obj, key, v)
				if v != nil && v.kind == "function" && v.result != nil && v.result.kind == "globalFactory" {
					l.wrapperFields(n, id, key, obj, v.result)
				}
			}
			if len(rhs) == 1 && key != nil && v != nil && v.kind == "function" && v.anchor == l.span(key) {
				l.documented(n, key)
			}
			continue
		}
		if !local && len(rhs) == 1 && vars.NamedChildCount() == 1 {
			if prior := l.refreshedModule(s, id, n); prior != nil {
				v = prior
			}
			l.noteCapture(s, n, id, v)
		}
		last = l.setName(s, id, v, local)
		if local && s == l.top && len(rhs) == 1 && vars.NamedChildCount() == 1 {
			l.noteFlag(s, n, last)
		}
	}
}

func (l *luaPass) setName(s *scope, id *ts.Node, v *luaValue, local bool) binding {
	if !local {
		if to, ok := s.lookup(l.text(id)); ok {
			if l.constants[to.span] {
				l.problem(id, "lua.const", "Cannot assign to a constant local")
			}
			l.reference(id, to)
			l.reassign(to.span, v)
			return to
		}
		s = l.top
	}
	kind := 13
	if v != nil && v.kind == "function" {
		kind = 12
	}
	to := l.local(s, id, v, kind)
	if !local {
		l.public(l.text(id), id)
		if v != nil && v.table != nil {
			v.global = l.text(id)
		}
	}
	return to
}

func (l *luaPass) loop(n *ts.Node, s *scope) {
	inner := &scope{parent: s}
	switch n.Kind() {
	case "for_statement":
		clause := n.ChildByFieldName("clause")
		if clause == nil {
			return
		}
		var iterator *luaValue
		for i, count := uint(1), clause.NamedChildCount(); i < count; i++ {
			exprs := clause.NamedChild(i)
			v := l.visit(exprs, s)
			if exprs.Kind() == "expression_list" && exprs.NamedChildCount() == 1 && exprs.NamedChild(0).Kind() == "function_call" {
				iterator = v
			}
		}
		names := clause.NamedChild(0)
		if names != nil && names.Kind() == "identifier" {
			l.local(inner, names, nil, 13)
		} else if names != nil && names.Kind() == "variable_list" {
			l.assign(names, inner, true)
			if iterator != nil && luaImported(iterator.each) {
				if item := names.NamedChild(1); item != nil && item.Kind() == "identifier" {
					l.values[l.span(item)] = &luaValue{link: iterator.each}
				}
			}
		}
	case "while_statement":
		l.visit(n.ChildByFieldName("condition"), s)
	}
	l.loops++
	l.block(n.ChildByFieldName("body"), inner)
	l.loops--
	if n.Kind() == "repeat_statement" {
		// The until condition can see locals declared in the loop.
		l.visit(n.ChildByFieldName("condition"), inner)
	}
}

func (l *luaPass) method(n *ts.Node, s *scope) {
	name := n.ChildByFieldName("name")
	if name == nil || name.IsMissing() {
		return
	}
	v := &luaValue{kind: "function"}
	id := name
	var receiver *luaValue
	if name.Kind() == "identifier" {
		local := n.Child(0).Kind() == "local"
		l.setName(s, id, v, local)
	} else {
		obj, key := l.selector(name, s)
		id = key
		// A method declared on a factory result belongs to that value.
		// Other invocations of the same factory keep their own methods.
		if obj.importedResult() && obj.table == nil && obj.global == "" {
			obj.table = &scope{}
		}
		if !l.replaceMethod(n, obj, id, v) && !l.branchMethod(n, obj, id, v) {
			l.setField(obj, id, v)
		}
		if name.Kind() == "method_index_expression" {
			receiver = obj
		}
	}
	if id != nil {
		l.documented(n, id)
	}
	// A local function (unlike a function expression) sees its own name.
	v.result = l.function(n, s, receiver).result
}

func (l *luaPass) function(n *ts.Node, s *scope, receiver *luaValue) *luaValue {
	inner := &scope{parent: s}
	if receiver != nil {
		pos := l.span(n).Start
		to := binding{span: protocol.Range{Start: pos, End: pos}, module: ambiguous}
		inner.put("self", to)
		l.values[to.span] = receiver
	}
	loops, varargs := l.loops, l.variadic
	l.loops, l.variadic = 0, false
	params := n.ChildByFieldName("parameters")
	if params != nil {
		for i, count := uint(0), params.NamedChildCount(); i < count; i++ {
			arg := params.NamedChild(i)
			if arg.Kind() == "identifier" {
				l.local(inner, arg, nil, 13)
			} else if arg.Kind() == "vararg_expression" {
				l.variadic = true
			}
		}
	}
	prior := l.installing
	l.installing = l.initializer(n, params, inner)
	result := l.block(n.ChildByFieldName("body"), inner)
	l.installing = prior
	l.loops, l.variadic = loops, varargs
	return &luaValue{kind: "function", result: result}
}

func luaString(n *ts.Node) *ts.Node {
	if n == nil || n.Kind() != "string" {
		return nil
	}
	return n.ChildByFieldName("content")
}

func (l *luaPass) call(n *ts.Node, s *scope) *luaValue {
	name := n.ChildByFieldName("name")
	fn := l.visit(name, s)
	args := n.ChildByFieldName("arguments")
	if args == nil {
		return nil
	}
	var first, second *luaValue
	var src *ts.Node
	argc := 0
	for i, count := uint(0), args.NamedChildCount(); i < count; i++ {
		arg := args.NamedChild(i)
		if arg.IsExtra() {
			continue
		}
		value := l.visit(arg, s)
		if l.installing != nil && l.installing.scope == s && arg.Kind() == "identifier" && fn != nil {
			l.noteInitializerCall(arg, fn.link)
		}
		switch argc {
		case 0:
			first, src = value, arg
		case 1:
			second = value
		}
		argc++
	}
	if fn == nil {
		return nil
	}
	if fn.link.module == qualified {
		switch fn.link.name {
		case "require":
			if content := luaString(src); argc == 1 && content != nil {
				spec := l.text(content)
				if spec != "" && !strings.ContainsAny(spec, "\\\x00\r\n") {
					l.module(src, spec)
					if l.guarded > 0 {
						l.guardedLibrary(s, n, spec)
					}
					return &luaValue{link: binding{module: spec}}
				}
			}
		case "setmetatable":
			return l.metatable(first, second)
		case "pairs":
			if argc == 1 && first != nil && luaImported(first.link) && !strings.Contains(first.link.name, luaEach) {
				link := first.link
				link.name = luaJoin(link.name, luaEach)
				return &luaValue{each: link}
			}
		case "assert":
			return first
		}
		if name.Kind() == "identifier" {
			if _, _, ok := luaInstalledPath(fn.link.name); ok {
				if saved, local := s.lookup(l.text(name)); local && !l.reassigned[saved.span] {
					return &luaValue{kind: "globalFactory", link: binding{module: qualified, name: fn.link.name + "()", span: saved.span}}
				}
			}
		}
		return nil
	}
	if fn.link.module != "" {
		if s == l.top && argc == 0 && fn.link.name == "" && n.Parent().Kind() == "chunk" && l.argumentsOf(name, "require") != nil && l.globalName(s, "require") {
			l.recordInstaller(fn.link.module)
		}
		l.initializeGlobal(s, fn.link, first)
		return &luaValue{link: binding{module: fn.link.module, name: fn.link.name + "()"}}
	}
	// Only a direct call of a local function with an explicit global
	// source merits checking the function's full set of consumers.
	if fn.kind == "function" && fn.anchor != (protocol.Range{}) && name != nil && name.Kind() == "identifier" &&
		first != nil && first.link.module == qualified && luaMemberName(first.link.name) && src != nil && src.Kind() == "identifier" {
		l.forwarded = append(l.forwarded, l.span(name))
	}
	if name != nil && name.Kind() == "identifier" && len(l.factories) > 0 {
		return l.factoryResult(fn, args, s)
	}
	return fn.result
}
