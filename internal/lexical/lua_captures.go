package lexical

import (
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	ts "github.com/tree-sitter/go-tree-sitter"
)

type luaCapture struct {
	slot  protocol.Range
	alias protocol.Range
	write *ts.Node
}

// A private callback can capture an uninitialized local. Delay binding its
// calls until the initializer and all consumers of the local are known.
func (l *luaPass) noteCapture(s *scope, n, id *ts.Node, v *luaValue) {
	if v == nil || s == l.top || v.link.module == "" {
		return
	}
	to, ok := s.lookup(l.text(id))
	if !ok || to != l.top.names[l.text(id)] || to.module != "" || l.values[to.span] != nil || l.reassigned[to.span] {
		return
	}
	block := n.Parent()
	if block == nil || block.Kind() != "block" || block.Parent() == nil {
		return
	}
	exprs := n.NamedChild(1)
	if exprs == nil || exprs.Kind() != "expression_list" || exprs.NamedChildCount() != 1 {
		return
	}
	expr := exprs.NamedChild(0)
	if luaImported(v.link) && v.link.name == "" && block.Parent().Kind() == "function_definition" {
		if _, shadow := s.lookup("_ENV"); !shadow && l.argumentsOf(expr, "require") != nil && l.globalName(s, "require") {
			loader, _ := s.lookup("require")
			l.captures = append(l.captures, luaCapture{slot: to.span, alias: loader.span, write: n})
		}
		return
	}
	if v.link.module != qualified || !strings.Contains(v.link.name, ".") || !luaPrivateFunction(block.Parent()) || expr.Kind() != "dot_index_expression" {
		return
	}
	base := expr.ChildByFieldName("table")
	if base == nil || base.Kind() != "identifier" {
		return
	}
	source, _ := s.lookup(l.text(base))
	l.captures = append(l.captures, luaCapture{slot: to.span, alias: source.span, write: n})
}

func luaPrivateFunction(n *ts.Node) bool {
	return n != nil && n.Kind() == "function_declaration" && n.Child(0) != nil && n.Child(0).Kind() == "local" && n.Parent() != nil && n.Parent().Kind() == "chunk"
}

func luaEnclosingFunction(n *ts.Node) *ts.Node {
	for ; n != nil; n = n.Parent() {
		if n.Kind() == "function_definition" || n.Kind() == "function_declaration" {
			if luaPrivateFunction(n) {
				return n
			}
			break
		}
	}
	return nil
}

type luaCapturePass struct {
	*luaPass
	root    *ts.Node
	source  string
	uses    map[protocol.Range][]protocol.Range
	targets map[protocol.Range]binding
	budget  int
}

func (l *luaPass) finishCaptures(root *ts.Node) {
	if len(l.captures) == 0 && len(l.forwarded) == 0 || l.file.partial {
		return
	}
	q := luaCapturePass{
		luaPass: l, root: root, source: string(l.src), budget: 256,
		uses: make(map[protocol.Range][]protocol.Range), targets: make(map[protocol.Range]binding),
	}
	for _, r := range l.refs {
		q.targets[r.span] = r.target
		if r.target.module == "" && r.target.span != r.span {
			q.uses[r.target.span] = append(q.uses[r.target.span], r.span)
		}
	}
	for _, capture := range l.captures {
		v := l.values[capture.slot]
		if v == nil || l.reassigned[capture.alias] {
			continue
		}
		if luaImported(v.link) {
			_, loaderChanged := l.exports[luaGlobal+"require"]
			_, packageChanged := l.exports[luaGlobal+"package"]
			if loaderChanged || packageChanged || l.writtenImports[v.link.module] || l.writtenImports[""] {
				continue
			}
			if capture.alias != (protocol.Range{}) && q.directAlias(capture.alias) != (binding{module: qualified, name: "require"}) {
				continue
			}
		}
		q.bindCaptured(capture.slot, capture.write, v.link)
	}
	for _, at := range l.forwarded {
		id := q.targets[at].span
		if uses := q.uses[id]; len(uses) != 0 && uses[0] == at {
			q.bindForwarded(id, uses)
		}
	}
}

func (q *luaCapturePass) node(at protocol.Range) *ts.Node {
	if q.budget <= 0 {
		return nil
	}
	q.budget--
	off, ok := protocol.Offset(q.source, at.Start)
	if !ok || off >= len(q.source) {
		return nil
	}
	n := q.root.NamedDescendantForByteRange(uint(off), uint(off+1))
	if n == nil || n.Kind() != "identifier" || q.span(n) != at {
		return nil
	}
	return n
}

func (q *luaCapturePass) bindCaptured(id protocol.Range, write *ts.Node, t binding) {
	decl := q.node(id)
	if decl == nil || decl.Parent() == nil || decl.Parent().Kind() != "variable_list" {
		return
	}
	if parent := decl.Parent().Parent(); parent == nil || parent.Kind() != "variable_declaration" {
		return
	}
	block := write.Parent()
	for i, count := uint(0), block.NamedChildCount(); i < count; i++ {
		if block.NamedChild(i).Kind() == "label_statement" {
			return
		}
	}
	var reads []*ts.Node
	var assigned bool
	for _, at := range q.uses[id] {
		n := q.node(at)
		if n == nil {
			return
		}
		p := n.Parent()
		if p == nil || p.Parent() == nil {
			return
		}
		if p.Kind() == "variable_list" && p.Parent().Id() == write.Id() {
			assigned = true
			continue
		}
		// Reject other writes, escapes, indexed access and any indirect receiver.
		if p.Kind() != "method_index_expression" && (p.Kind() != "dot_index_expression" || !luaImported(t)) ||
			p.ChildByFieldName("table") == nil || p.ChildByFieldName("table").Id() != n.Id() || !luaCalledDirectly(p) {
			return
		}
		if n.StartByte() < write.StartByte() {
			reads = append(reads, p)
		}
	}
	if !assigned {
		return
	}
	for _, read := range reads {
		fn := luaEnclosingFunction(read)
		if fn == nil {
			continue
		}
		if luaImported(t) {
			if !q.laterConsumers(fn, write) {
				continue
			}
		} else if !q.afterAssignment(fn, write) {
			continue
		}
		method := read.ChildByFieldName("method")
		if method == nil {
			method = read.ChildByFieldName("field")
		}
		if method != nil {
			q.reference(method, binding{module: t.module, name: luaJoin(t.name, q.text(method))})
		}
	}
}

// The callback must have just one consumer. It can be passed directly after
// initialization or stored in a private literal list consumed by a private
// registration function that is only called after the same assignment.
func (q *luaCapturePass) afterAssignment(fn, write *ts.Node) bool {
	name := fn.ChildByFieldName("name")
	if name == nil {
		return false
	}
	use := q.onlyRead(q.span(name), false)
	if use == nil {
		return false
	}
	parent := use.Parent()
	if parent.Kind() == "arguments" {
		call := parent.Parent()
		return call.Kind() == "function_call" && call.Parent().Id() == write.Parent().Id() && call.StartByte() > write.EndByte()
	}
	value := use
	for depth := 0; depth < 2 && value.Parent().Kind() == "field"; depth++ {
		field := value.Parent()
		if field.ChildByFieldName("name") != nil || field.Parent().Kind() != "table_constructor" {
			return false
		}
		value = field.Parent()
	}
	exprs := value.Parent()
	if value == use || exprs.Kind() != "expression_list" || exprs.NamedChildCount() != 1 {
		return false
	}
	assign := exprs.Parent()
	if assign.Kind() != "assignment_statement" || assign.Parent().Kind() != "variable_declaration" || assign.Parent().Parent().Kind() != "chunk" {
		return false
	}
	vars := assign.NamedChild(0)
	if vars == nil || vars.NamedChildCount() != 1 {
		return false
	}
	list := q.onlyRead(q.span(vars.NamedChild(0)), false)
	if list == nil || list.Parent().Kind() != "arguments" || list.Parent().NamedChildCount() != 1 {
		return false
	}
	call := list.Parent().Parent()
	if call.Kind() != "function_call" || call.Parent().Kind() != "expression_list" || call.Parent().Parent().Kind() != "for_generic_clause" {
		return false
	}
	registrar := luaEnclosingFunction(call)
	if registrar == nil {
		return false
	}
	registrarName := registrar.ChildByFieldName("name")
	if registrarName == nil {
		return false
	}
	invoke := q.onlyRead(q.span(registrarName), true)
	if invoke == nil {
		return false
	}
	statement := invoke.Parent()
	return statement.Kind() == "function_call" && statement.Parent().Id() == write.Parent().Id() && statement.StartByte() > write.EndByte()
}

func (q *luaCapturePass) onlyRead(span protocol.Range, allowReplacement bool) *ts.Node {
	var found *ts.Node
	for _, at := range q.uses[span] {
		n := q.node(at)
		if n == nil {
			return nil
		}
		// Replacing the registrar cannot call or expose its original closure.
		// Any read of that closure on the right-hand side still counts.
		if allowReplacement && n.Parent().Kind() == "variable_list" && n.Parent().Parent().Kind() == "assignment_statement" {
			continue
		}
		if found != nil {
			return nil
		}
		found = n
	}
	return found
}

func luaCalledDirectly(n *ts.Node) bool {
	p := n.Parent()
	if p == nil || p.Kind() != "function_call" {
		return false
	}
	name := p.ChildByFieldName("name")
	return name != nil && name.Id() == n.Id()
}

// An argument closure must belong to a standalone call of an unshadowed
// global. Do not follow callback variables or a computed registration target.
func (q *luaCapturePass) callbackCall(fn *ts.Node) *ts.Node {
	if fn == nil || fn.Kind() != "function_definition" || fn.Parent() == nil || fn.Parent().Kind() != "arguments" {
		return nil
	}
	call := fn.Parent().Parent()
	if call == nil || call.Kind() != "function_call" || call.Parent() == nil {
		return nil
	}
	name := call.ChildByFieldName("name")
	if name == nil || name.Kind() != "identifier" || q.targets[q.span(name)] != (binding{module: qualified, name: q.text(name)}) {
		return nil
	}
	return call
}

// The module slot starts as nil and has only one possible non-nil source.
// No ordering of a scheduler is assumed. Restrict private helpers to direct
// calls inside later callback registrations in the same block.
func (q *luaCapturePass) laterConsumers(fn, write *ts.Node) bool {
	init := q.callbackCall(write.Parent().Parent())
	name := fn.ChildByFieldName("name")
	if init == nil || name == nil || init.Parent().Kind() != "block" && init.Parent().Kind() != "chunk" {
		return false
	}
	users := q.uses[q.span(name)]
	for _, at := range users {
		use := q.node(at)
		if use == nil || !luaCalledDirectly(use) || use.StartByte() < init.EndByte() {
			return false
		}
		n := use
		for n != nil && n.Kind() != "function_definition" && n.Kind() != "function_declaration" {
			n = n.Parent()
		}
		for {
			call := q.callbackCall(n)
			if call == nil {
				return false
			}
			if call.Parent().Id() == init.Parent().Id() {
				break
			}
			if call.Parent().Kind() != "block" {
				return false
			}
			n = call.Parent().Parent()
		}
	}
	return len(users) != 0
}
