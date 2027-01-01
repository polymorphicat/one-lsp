package lexical

import (
	"path/filepath"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	ts "github.com/tree-sitter/go-tree-sitter"
)

const (
	luaGate    = "\x00lua-runtime."
	luaPatch   = luaGlobal + "\x00lua-patch."
	luaStartup = luaGlobal + "\x00lua-startup."
)

// Identify a runtime feature by a global property and a literal value. A
// local predicate may hold the equality, optionally guarded by the root.
func (l *luaPass) runtimeGate(s *scope, test *ts.Node) string {
	if test == nil {
		return ""
	}
	if test.Kind() == "identifier" {
		to, ok := s.lookup(l.text(test))
		if ok && !l.reassigned[to.span] {
			return l.flags[to.span]
		}
		return ""
	}
	op, left, right := test.ChildByFieldName("operator"), test.ChildByFieldName("left"), test.ChildByFieldName("right")
	if op == nil || left == nil || right == nil {
		return ""
	}
	if l.text(op) == "and" && left.Kind() == "identifier" && right.Kind() == "binary_expression" && right.ChildByFieldName("operator") != nil && right.ChildByFieldName("operator").Kind() == "==" {
		if flag := l.runtimeGate(s, right); strings.HasPrefix(flag, l.text(left)+".") {
			return flag
		}
		return ""
	}
	lit := luaString(right)
	if l.text(op) != "==" || left.Kind() != "dot_index_expression" || lit == nil {
		return ""
	}
	name := l.text(left)
	root, _, _ := strings.Cut(name, ".")
	if _, rebound := s.lookup("_ENV"); rebound || !l.globalName(s, root) || strings.ContainsAny(name, "()[] \t\n") {
		return ""
	}
	return name + "\x00" + l.text(lit)
}

func (l *luaPass) noteFlag(s *scope, n *ts.Node, to binding) {
	list := n.NamedChild(1)
	if list == nil || list.Kind() != "expression_list" || list.NamedChildCount() != 1 {
		return
	}
	if flag := l.runtimeGate(s, list.NamedChild(0)); flag != "" {
		if l.flags == nil {
			l.flags = make(map[protocol.Range]string)
		}
		l.flags[to.span] = flag
	}
}

func (l *luaPass) guardedLibrary(s *scope, call *ts.Node, module string) {
	block := call.Parent()
	for block != nil && block.Kind() != "block" {
		switch block.Kind() {
		case "dot_index_expression", "expression_list", "assignment_statement", "variable_declaration":
			block = block.Parent()
		default:
			return
		}
	}
	if block == nil || block.Parent().Kind() != "if_statement" || block.Parent().Parent().Kind() != "chunk" {
		return
	}
	branch := block.Parent()
	flag := l.runtimeGate(s, branch.ChildByFieldName("condition"))
	root, _, hasMember := strings.Cut(module, ".")
	if !hasMember || !strings.HasPrefix(flag, root+".") || branch.ChildByFieldName("alternative") != nil {
		return
	}
	name := luaGate + module
	if prior, ok := l.exports[name]; ok && prior.name != flag {
		flag = ""
	}
	l.exports[name] = binding{module: qualified, span: l.span(branch), name: flag}
}

// Reads above the guarded import or in the opposite subsystem cannot
// acquire the field just because they share its spelling.
func (l *luaPass) gateApplies(s *scope, id *ts.Node, gate binding) bool {
	at := l.span(id).Start
	if protocol.Compare(at, gate.span.End) < 0 {
		return false
	}
	if l.guarded == 0 {
		return true
	}
	path, _, _ := strings.Cut(gate.name, "\x00")
	for n := id.Parent(); n != nil; n = n.Parent() {
		if n.Kind() != "if_statement" {
			continue
		}
		test, block := n.ChildByFieldName("condition"), n.ChildByFieldName("consequence")
		if test == nil || block == nil {
			continue
		}
		yes := l.span(block).Contains(at)
		if test.Kind() == "unary_expression" && test.Child(0) != nil && test.Child(0).Kind() == "not" {
			yes = !yes
			test = test.NamedChild(0)
		}
		flag := l.runtimeGate(s, test)
		if strings.HasPrefix(flag, path+"\x00") && (flag == gate.name) != yes {
			return false
		}
	}
	return true
}

func luaInstallerBlock(block *ts.Node) bool {
	if block == nil || block.Kind() != "block" {
		return false
	}
	if block.Parent().Kind() == "do_statement" {
		block = block.Parent().Parent()
	}
	for _, kind := range []string{"block", "function_definition", "expression_list", "return_statement", "chunk"} {
		if block == nil || block.Kind() != kind {
			return false
		}
		block = block.Parent()
	}
	return true
}

// A returned installer can wrap a global and replace itself on the first
// call. The nested assignment is a write, not a second declaration. Keep
// this separate from ordinary globals until a matching invocation is known.
func (l *luaPass) lazyPatch(s *scope, n, id, field *ts.Node, obj, v *luaValue) bool {
	if l.guarded == 0 || v == nil || v.kind != "function" || field == nil || obj == nil || obj.link.module != qualified || l.file.partial {
		return false
	}
	branch := n.Parent().Parent()
	if branch == nil || branch.Kind() != "if_statement" || branch.ChildByFieldName("alternative") != nil {
		return false
	}
	if !luaInstallerBlock(branch.Parent()) {
		return false
	}
	key := luaJoin(obj.link.name, l.text(field))
	root, _, _ := strings.Cut(key, ".")
	gate := l.runtimeGate(s, branch.ChildByFieldName("condition"))
	if !strings.HasPrefix(gate, root+".") || l.text(id) != "_G."+key {
		return false
	}
	return l.lazyReplacement(s, n, id, field, key, gate)
}

func (l *luaPass) lazyReplacement(s *scope, n, id, field *ts.Node, key, gate string) bool {
	list := n.NamedChild(1)
	if list == nil || list.NamedChildCount() != 1 || list.NamedChild(0).Kind() != "function_definition" {
		return false
	}
	body := list.NamedChild(0).ChildByFieldName("body")
	if body == nil || body.NamedChildCount() < 2 {
		return false
	}
	write, ret := body.NamedChild(body.NamedChildCount()-2), body.NamedChild(body.NamedChildCount()-1)
	if write.Kind() != "assignment_statement" || write.NamedChildCount() != 2 || l.text(write.NamedChild(0)) != l.text(id) || ret.Kind() != "return_statement" || ret.NamedChildCount() != 1 {
		return false
	}
	name := l.text(write.NamedChild(1))
	to, ok := s.names[name]
	helper := l.values[to.span]
	if !ok || helper == nil || helper.kind != "function" || l.reassigned[to.span] || ret.NamedChild(0).NamedChildCount() != 1 {
		return false
	}
	call := ret.NamedChild(0).NamedChild(0)
	if l.argumentsOf(call, name) == nil {
		return false
	}
	for _, at := range []*ts.Node{write.NamedChild(1), call.ChildByFieldName("name")} {
		if r, ok := l.file.refAt(l.span(at).Start); !ok || r.target != to {
			return false
		}
	}
	restore := write.NamedChild(0).NamedChild(0)
	if restore == nil || restore.Kind() != "dot_index_expression" || restore.ChildByFieldName("field") == nil {
		return false
	}
	restored := l.span(restore.ChildByFieldName("field"))
	t := binding{span: l.span(field)}
	found := false
	for i := len(l.refs) - 1; i >= 0; i-- {
		if l.refs[i].span == restored && l.refs[i].target == (binding{module: qualified, name: key}) {
			l.refs[i].target = t
			found = true
			break
		}
	}
	if !found {
		return false
	}
	l.reference(field, t)
	if _, exists := l.exports[luaPatch+key]; exists {
		t = binding{module: ambiguous}
	}
	l.exports[luaPatch+key] = t
	l.exports[luaGate+key] = binding{module: qualified, name: gate}
	return true
}

func (idx *Index) luaPatchSource(f *file, receiver, member string, gate protocol.Range) (*file, binding) {
	if ctor, ok := strings.CutSuffix(receiver, "()"); ok {
		factory, unique := idx.memberAt(f, idx.root(f.dir), luaGlobal+ctor, protocol.Location{})
		if !unique || factory.URI == "" || factory.URI == f.uri {
			return nil, binding{}
		}
		dep := idx.files[protocol.FilePath(factory.URI)]
		if dep == nil || dep.lua == nil {
			return nil, binding{}
		}
		if t, ok := dep.exports[luaPatch+receiver+"."+member]; ok && t.module == "" {
			return dep, t
		}
		return nil, binding{}
	}
	guard := f.exports[luaGate+receiver]
	if guard.name == "" || guard.span != gate {
		return nil, binding{}
	}
	root := idx.root(f.dir)
	key := receiver + "." + member
	var from *file
	for _, dep := range idx.qualified[luaPatch+key] {
		if idx.root(dep.dir) != root || dep.exports[luaGate+key].name != guard.name {
			continue
		}
		if from != nil || dep.exports[luaPatch+key].module != "" {
			return nil, binding{}
		}
		from = dep
	}
	if from == nil {
		return nil, binding{}
	}
	return from, from.exports[luaPatch+key]
}

func (l *luaPass) recordInstaller(module string) {
	name := strings.ReplaceAll(strings.TrimSuffix(module, ".lua"), ".", "/")
	key := luaStartup + luaModuleLeaf(name)
	if prior, ok := l.exports[key]; ok && prior.module != module {
		module = ambiguous
	}
	l.exports[key] = binding{module: module}
}

func luaModuleLeaf(path string) string {
	leaf := strings.TrimSuffix(filepath.Base(path), ".lua")
	if leaf == "init" {
		return filepath.Base(filepath.Dir(path))
	}
	return leaf
}

// LuaPatchInput identifies a possible installer by its own file name. The
// definition still requires an actual top-level call to that exact module.
func (idx *Index) LuaPatchInput(path string, at protocol.Position) string {
	f := idx.files[path]
	r, ok := f.refAt(at)
	if !ok || r.target.module != qualified {
		return ""
	}
	receiver, member, ok := luaInstalledPath(r.target.name)
	if ok {
		if dep, _ := idx.luaPatchSource(f, receiver, member, r.target.span); dep != nil {
			return luaModuleLeaf(protocol.FilePath(dep.uri))
		}
	}
	return ""
}

func (idx *Index) luaPatchMember(f *file, receiver, member string, gate protocol.Range) protocol.Location {
	dep, t := idx.luaPatchSource(f, receiver, member, gate)
	if dep == nil {
		return protocol.Location{}
	}
	key := luaStartup + luaModuleLeaf(protocol.FilePath(dep.uri))
	for _, caller := range idx.qualified[key] {
		if idx.root(caller.dir) == idx.root(f.dir) && luaImported(caller.exports[key]) && idx.imported(caller, caller.exports[key].module) == dep {
			return protocol.Location{URI: dep.uri, Range: t.span}
		}
	}
	return protocol.Location{}
}

// An installer can replace a factory with a wrapper around a saved local
// copy. Only publish functions assigned directly to the object it returns.
func (l *luaPass) wrapperFields(n, id, field *ts.Node, obj, result *luaValue) {
	if obj == nil || obj.link.module != qualified || result.table == nil || field == nil || l.guarded != 0 || l.file.partial || !luaInstallerBlock(n.Parent()) {
		return
	}
	key := luaJoin(obj.link.name, l.text(field))
	if l.text(id) != "_G."+key || result.link.name != key+"()" || protocol.Compare(result.link.span.Start, l.span(n).Start) >= 0 {
		return
	}
	list := n.NamedChild(1)
	if list == nil || list.NamedChildCount() != 1 || list.NamedChild(0).Kind() != "function_definition" {
		return
	}
	body := list.NamedChild(0).ChildByFieldName("body")
	if body == nil {
		return
	}
	for i, count := uint(0), body.NamedChildCount(); i < count; i++ {
		stmt := body.NamedChild(i)
		if stmt.Kind() != "assignment_statement" || stmt.NamedChildCount() != 2 || stmt.NamedChild(0).NamedChildCount() != 1 {
			continue
		}
		target := stmt.NamedChild(0).NamedChild(0).ChildByFieldName("field")
		if target == nil || target.Kind() != "identifier" {
			continue
		}
		name := l.text(target)
		to, ok := result.table.names[name]
		if !ok || to.span != l.span(target) || l.reassigned[to.span] {
			continue
		}
		fn := l.values[to.span]
		if fn == nil || fn.kind != "function" || l.reassigned[fn.anchor] {
			continue
		}
		l.exports[luaPatch+result.link.name+"."+name] = to
	}
}
