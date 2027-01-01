package lexical

import (
	"github.com/polymorphicat/one-lsp/internal/protocol"
	ts "github.com/tree-sitter/go-tree-sitter"
)

// A cache refresh can preserve an existing require binding. It does not
// establish a new import for an arbitrary read of the module registry.
func (l *luaPass) refreshedModule(s *scope, id, assign *ts.Node) *luaValue {
	to, ok := s.lookup(l.text(id))
	if !ok || l.registryChanged || l.reassigned[to.span] {
		return nil
	}
	prior := l.values[to.span]
	if prior == nil || !luaImported(prior.link) || prior.link.name != "" {
		return nil
	}
	if _, rebound := s.lookup("_ENV"); rebound || !l.globalName(s, "assert") || !l.globalName(s, "package") {
		return nil
	}
	list := assign.NamedChild(1)
	if list == nil || list.Kind() != "expression_list" || list.NamedChildCount() != 1 {
		return nil
	}
	args := l.argumentsOf(list.NamedChild(0), "assert")
	if args == nil || args.NamedChildCount() != 1 || l.registryKey(args.NamedChild(0)) != prior.link.module {
		return nil
	}
	return prior
}

// A local copy of a global (local fn = fn) keeps its exact identity.
func (l *luaPass) globalName(s *scope, name string) bool {
	to, shadow := s.lookup(name)
	if !shadow {
		return true
	}
	v := l.values[to.span]
	return v != nil && v.link == (binding{module: qualified, name: name}) && !l.reassigned[to.span]
}

func (l *luaPass) argumentsOf(n *ts.Node, name string) *ts.Node {
	if n == nil || n.Kind() != "function_call" {
		return nil
	}
	id := n.ChildByFieldName("name")
	if id == nil || id.Kind() != "identifier" || l.text(id) != name {
		return nil
	}
	return n.ChildByFieldName("arguments")
}

func (l *luaPass) registryKey(n *ts.Node) string {
	if n == nil || n.Kind() != "bracket_index_expression" {
		return ""
	}
	table, key := n.ChildByFieldName("table"), luaString(n.ChildByFieldName("field"))
	if table == nil || key == nil || l.text(table) != "package.loaded" {
		return ""
	}
	return l.text(key)
}

// A top-level declaration on the same table replaces an earlier top-level
// method. Aliases saved before the second declaration keep their old target.
func (l *luaPass) replaceMethod(n *ts.Node, obj *luaValue, id *ts.Node, value *luaValue) bool {
	if obj == nil || obj.table == nil || obj.base != nil || obj.link.module != "" || id == nil || n.Parent().Kind() != "chunk" {
		return false
	}
	if l.topMethods == nil {
		l.topMethods = make(map[protocol.Range]bool)
	}
	prior, exists := obj.table.names[l.text(id)]
	if exists && (!l.topMethods[prior.span] || l.reassigned[prior.span]) {
		return false
	}
	l.topMethods[l.span(id)] = true
	if !exists {
		return false
	}
	l.local(obj.table, id, value, 6)
	return true
}

const luaAlternate = "\x00lua-alternate"

// A compatibility module may delegate its complete API before constructing
// its own table. Only accept a leading, nonconstant guard with a literal
// require as its sole return. A cache reset must name that exact import.
func (l *luaPass) alternateModule(root *ts.Node, result *luaValue) {
	if result == nil || result.table == nil || len(l.file.imports) == 0 || l.file.partial {
		return
	}
	guard := root.NamedChild(0)
	for guard != nil && guard.IsExtra() {
		guard = guard.NextNamedSibling()
	}
	if guard == nil || guard.Kind() != "if_statement" || guard.ChildByFieldName("alternative") != nil || !l.runtimeFlag(guard.ChildByFieldName("condition"), 0) {
		return
	}
	block := guard.ChildByFieldName("consequence")
	if block == nil || block.NamedChildCount() < 1 || block.NamedChildCount() > 2 {
		return
	}
	ret := block.NamedChild(block.NamedChildCount() - 1)
	if ret.Kind() != "return_statement" || ret.NamedChildCount() != 1 {
		return
	}
	list := ret.NamedChild(0)
	if list.Kind() != "expression_list" || list.NamedChildCount() != 1 {
		return
	}
	args := l.argumentsOf(list.NamedChild(0), "require")
	if args == nil || args.NamedChildCount() != 1 {
		return
	}
	lit := luaString(args.NamedChild(0))
	if lit == nil || l.text(lit) != l.file.imports[0] {
		return
	}
	if block.NamedChildCount() == 2 {
		write := block.NamedChild(0)
		if write.Kind() != "assignment_statement" || write.NamedChildCount() != 2 {
			return
		}
		left, right := write.NamedChild(0), write.NamedChild(1)
		if left.NamedChildCount() != 1 || right.NamedChildCount() != 1 || right.NamedChild(0).Kind() != "nil" || l.registryKey(left.NamedChild(0)) != l.text(lit) {
			return
		}
	}
	l.exports[luaAlternate] = binding{module: l.text(lit)}
}

func (l *luaPass) runtimeFlag(n *ts.Node, depth int) bool {
	if n == nil || depth > 12 {
		return false
	}
	switch n.Kind() {
	case "identifier":
		return true
	case "dot_index_expression":
		return l.runtimeFlag(n.ChildByFieldName("table"), depth+1)
	case "binary_expression":
		op, left, right := n.ChildByFieldName("operator"), n.ChildByFieldName("left"), n.ChildByFieldName("right")
		if op == nil || right == nil || !l.runtimeFlag(left, depth+1) {
			return false
		}
		switch l.text(op) {
		case "and", "or":
			return l.runtimeFlag(right, depth+1)
		case "==", "~=":
			switch right.Kind() {
			case "nil", "true", "false", "string":
				return true
			}
		}
	}
	return false
}

func (idx *Index) luaAlternative(f *file, t binding, first protocol.Location, imported func(*file, string) *file) protocol.Location {
	if first.URI == "" || !luaImported(t) || !luaMemberName(t.name) {
		return protocol.Location{}
	}
	dep := idx.files[protocol.FilePath(first.URI)]
	if dep == nil || dep.lua == nil {
		return protocol.Location{}
	}
	alt, ok := dep.exports[luaAlternate]
	if !ok || idx.imported(f, t.module) != dep || dep.exports[t.name].span != first.Range || !dep.luaFunction(t.name) {
		return protocol.Location{}
	}
	other := imported(dep, alt.module)
	if other == nil || other == dep || !other.luaFunction(t.name) {
		return protocol.Location{}
	}
	return protocol.Location{URI: other.uri, Range: other.exports[t.name].span}
}
