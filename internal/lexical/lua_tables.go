package lexical

import (
	"path/filepath"
	"strings"

	ts "github.com/tree-sitter/go-tree-sitter"
)

// Resolve only manifest entries. No package searcher, bytecode, user code or
// filesystem lookup runs when a buffer opens.
func luaPath(root, dir, spec string, known func(string) bool) string {
	if strings.ContainsAny(spec, "\\:\x00") {
		return ""
	}
	spec = strings.TrimSuffix(spec, ".lua")
	if spec == "" || spec == "." || spec == ".." {
		return ""
	}
	bases := []string{root, filepath.Join(root, "lua"), filepath.Join(root, "src"), filepath.Join(root, "lib"), dir}
	if strings.HasPrefix(spec, "./") || strings.HasPrefix(spec, "../") {
		bases = []string{dir}
	} else if !strings.Contains(spec, "/") {
		if strings.HasPrefix(spec, ".") || strings.Contains(spec, "..") {
			return ""
		}
		spec = strings.ReplaceAll(spec, ".", "/")
	}
	for _, base := range bases {
		path := filepath.Join(base, filepath.FromSlash(spec))
		if known(path + ".lua") {
			return path + ".lua"
		}
		if init := filepath.Join(path, "init.lua"); known(init) {
			return init
		}
	}
	return ""
}

func (l *luaPass) selector(n *ts.Node, s *scope) (*luaValue, *ts.Node) {
	obj := l.visit(n.ChildByFieldName("table"), s)
	field := n.ChildByFieldName("field")
	switch n.Kind() {
	case "method_index_expression":
		field = n.ChildByFieldName("method")
	case "bracket_index_expression":
		l.visit(field, s)
		field = luaString(field)
	}
	return obj, field
}

func (v *luaValue) importedResult() bool {
	return v != nil && luaImported(v.link) && strings.HasSuffix(v.link.name, "()")
}

func (l *luaPass) member(obj *luaValue, id *ts.Node, s *scope) *luaValue {
	if obj == nil || id == nil || id.IsMissing() {
		return nil
	}
	l.offer(id, obj.table, obj.link)
	key := l.text(id)
	if obj.kind == "globalFactory" && obj.table == nil {
		if luaMemberName(key) && obj.link.module == qualified {
			l.reference(id, binding{module: qualified, name: luaJoin(obj.link.name, key)})
		}
		return nil
	}
	if obj.table != nil {
		if to, ok := obj.table.lookup(key); ok {
			if alt, ok := l.file.lua.branches[to.span]; ok && alt.otherwise.Contains(l.span(id).Start) {
				to = binding{span: alt.other}
			}
			l.reference(id, to)
			return l.values[to.span]
		}
		// A function can call a method assigned later to the same table.
		if !obj.importedResult() {
			l.use(id, obj.table, key, "")
			return nil
		}
	}
	if obj.link.module == "" || !luaMemberName(key) || len(obj.link.name)+len(key) > 1024 {
		return nil
	}
	link := obj.link
	link.name = luaJoin(link.name, key)
	if obj.initializer != "" {
		return l.initializedMember(obj, id, link)
	}
	if link.module == qualified {
		if gate := l.exports[luaGate+obj.link.name]; gate.name != "" && s != nil && l.gateApplies(s, id, gate) {
			link.span = gate.span
		}
		if installed, ok := l.installed[link.name]; ok {
			if installed.module == ambiguous {
				return nil
			}
			l.reference(id, installed)
			return l.values[installed.span]
		}
	}
	l.reference(id, link)
	if link.module == qualified {
		if to, ok := l.exports[luaGlobal+link.name]; ok {
			if to.module != "" {
				return nil
			}
			return l.values[to.span]
		}
	}
	return &luaValue{link: link}
}

func (l *luaPass) table(n *ts.Node, s *scope) *luaValue {
	obj := &luaValue{kind: "table", table: &scope{}}
	if brace := n.Child(0); brace != nil && !brace.IsMissing() {
		obj.literal = l.span(brace)
	}
	for i, count := uint(0), n.NamedChildCount(); i < count; i++ {
		field := n.NamedChild(i)
		if field.Kind() != "field" {
			continue
		}
		name := field.ChildByFieldName("name")
		if field.Child(0) != nil && field.Child(0).Kind() == "[" {
			l.visit(name, s)
			name = luaString(name)
		}
		value := l.visit(field.ChildByFieldName("value"), s)
		l.setField(obj, name, value)
	}
	return obj
}

func (l *luaPass) markImportWrite(module string) {
	if l.writtenImports == nil {
		l.writtenImports = make(map[string]bool)
	}
	l.writtenImports[module] = true
}

func (l *luaPass) setField(obj *luaValue, id *ts.Node, v *luaValue) {
	if obj != nil && luaImported(obj.link) && !obj.importedResult() {
		l.markImportWrite(obj.link.module)
	}
	if obj != nil && obj.link.module == qualified {
		switch obj.link.name {
		case "package.loaded", "package.preload":
			l.registryChanged = true
			// An unknown key can affect every module.
			module := ""
			if id != nil && !strings.Contains(l.text(id), "\\") {
				module = l.text(id)
			}
			l.markImportWrite(module)
		case "package":
			if id == nil || l.text(id) == "loaded" || l.text(id) == "preload" {
				l.registryChanged = true
				l.markImportWrite("")
			}
		}
	}
	if obj != nil && obj.kind == "globalFactory" {
		if id == nil {
			obj.link = binding{}
		}
		if obj.table == nil {
			obj.table = &scope{}
		}
	}
	if id == nil || obj == nil || id.IsMissing() {
		return
	}
	if obj.table != nil {
		if obj == v && l.text(id) == "__index" {
			obj.instance = false
		}
		if prior, ok := obj.table.names[l.text(id)]; ok {
			l.reference(id, prior)
			l.reassign(prior.span, v)
			return
		}
		kind := 8
		if v != nil && v.kind == "function" {
			kind = 6
		}
		l.local(obj.table, id, v, kind)
		if obj.global != "" && l.deferred == 0 && l.guarded == 0 && luaMemberName(l.text(id)) {
			l.public(luaJoin(obj.global, l.text(id)), id)
		}
		return
	}
	if obj.link.module == qualified && luaMemberName(l.text(id)) {
		key := luaJoin(obj.link.name, l.text(id))
		if _, installed := l.exports[luaPatch+key]; installed {
			l.exports[luaPatch+key] = binding{module: ambiguous}
		}
		if l.guarded > 0 && l.deferred == 0 && obj.link.name != "" && v.importedResult() {
			// A conditional installation can supply its concrete receiver
			// in this file. Keep the association private to this parse.
			if l.installed == nil {
				l.installed = make(map[string]binding)
			}
			target := binding{span: l.span(id)}
			l.reference(id, target)
			l.values[target.span] = v
			_, global := l.exports[luaGlobal+key]
			if _, exists := l.installed[key]; exists || global {
				target = binding{module: ambiguous}
			}
			l.installed[key] = target
			return
		}
		if (l.deferred > 0 || l.guarded > 0) && obj.link.name != "" {
			// A helper, callback or conditional may patch a global for
			// a single context. Keep the write as a reference without
			// publishing a workspace-wide declaration of that member.
			l.reference(id, binding{module: qualified, name: key})
			return
		}
		delete(l.installed, key)
		l.reference(id, binding{span: l.span(id)})
		l.values[l.span(id)] = v
		l.public(key, id)
	} else if obj.link.module != "" {
		l.member(obj, id, nil)
	}
}

func (l *luaPass) metatable(first, second *luaValue) *luaValue {
	if second == nil || second.table == nil {
		return first
	}
	target, ok := second.table.lookup("__index")
	if !ok {
		return first
	}
	index := l.values[target.span]
	if index == nil || (index.table == nil && !luaImported(index.link)) {
		return first
	}
	if first == nil || first.table == nil {
		return &luaValue{kind: "table", table: &scope{parent: index.table}, base: index, instance: true}
	}
	// Retain the explicit edge even when setmetatable is used for its side
	// effect. A separate lexical view prevents cycles in scope.lookup.
	first.base = index
	first.instance = index == second
	view := *first
	view.table = &scope{names: first.table.names, parent: index.table}
	return &view
}

func luaMemberName(key string) bool {
	return key != "" && !strings.ContainsAny(key, ".()\x00")
}

func luaJoin(prefix, part string) string {
	if prefix == "" {
		return part
	}
	if part == "" {
		return prefix
	}
	return prefix + "." + part
}

const (
	luaGlobal  = "\x00lua-global."
	luaForward = "\x00lua-forward."
)

func (l *luaPass) public(key string, id *ts.Node) {
	to := binding{span: l.span(id)}
	if previous, ok := l.exports[luaGlobal+key]; ok && previous != to {
		to = binding{module: ambiguous}
	}
	l.exports[luaGlobal+key] = to
}

// LDoc @function records a public name, including names exposed by a
// factory under a global table. Require an exact leaf and adjacent comments.
func (l *luaPass) documented(n, id *ts.Node) bool {
	row := n.StartPosition().Row
	c := n.PrevNamedSibling()
	if p := n.Parent(); c == nil && p != nil && p.Kind() == "block" {
		// Leading comments for a block precede the block node itself.
		c = p.PrevNamedSibling()
	}
	if n.Kind() == "if_statement" && row > 0 {
		row-- // one separator before a documented branch pair
	}
	for ; c != nil && c.Kind() == "comment" && c.EndPosition().Row+1 >= row; c = c.PrevNamedSibling() {
		row = c.StartPosition().Row
		line := strings.TrimSpace(strings.TrimLeft(l.text(c), "-"))
		name, ok := strings.CutPrefix(line, "@function ")
		if !ok {
			continue
		}
		name, _, _ = strings.Cut(strings.TrimSpace(name), "(")
		name = strings.ReplaceAll(strings.TrimSpace(name), ":", ".")
		if strings.HasSuffix(name, "."+l.text(id)) && !strings.ContainsAny(name, " \t\n") {
			l.public(name, id)
			l.exports[luaDocumented+name] = binding{span: l.span(id)}
			return true
		}
		return false
	}
	return false
}

// A returned table describes the module. Track nested tables and static
// factory results without retaining scopes or references to other files.
func (l *luaPass) export(v *luaValue) {
	active := map[*luaValue]bool{}
	budget := 4096
	var add func(*luaValue, string, int)
	add = func(value *luaValue, prefix string, depth int) {
		if value == nil || depth > 12 || budget < 0 || len(prefix) > 1024 || active[value] {
			return
		}
		active[value] = true
		defer delete(active, value)
		if target := value.typeSource(); target != (binding{}) {
			l.file.lua.exported[prefix] = target
		}
		if value.base != nil && luaImported(value.base.link) {
			l.exports[luaForward+prefix] = value.base.link
		}
		if value.link.module != "" && value.link.module != qualified {
			l.exports[luaForward+prefix] = value.link
		}
		if value.result != nil {
			add(value.result, prefix+"()", depth+1)
		}
		for st := value.table; st != nil; st = st.parent {
			for key, to := range st.names {
				if !luaMemberName(key) {
					continue
				}
				name := luaJoin(prefix, key)
				if _, exists := l.exports[name]; exists {
					continue
				}
				budget--
				if budget < 0 {
					return
				}
				l.exports[name] = to
				add(l.values[to.span], name, depth+1)
			}
		}
	}
	add(v, "", 0)
	// Never publish a random subset of a pathological graph.
	if budget < 0 {
		clear(l.exports)
		clear(l.file.lua.exported)
	}
}

// Preserve an unresolved path through a re-export, e.g. return require("api").
func luaExport(dep *file, key string) (binding, bool) {
	if member, indexed := strings.CutPrefix(key, luaSingleEntry+"."); indexed {
		item := dep.exports[luaSingleEntry]
		if item.name == "" || !luaMemberName(member) {
			return binding{}, false
		}
		key = luaJoin(item.name, member)
	}
	if hit, ok := dep.exports[key]; ok {
		return hit, true
	}
	return luaForwarded(dep, key)
}

func luaForwarded(dep *file, key string) (binding, bool) {
	for prefix := key; ; {
		if origin, ok := dep.exports[luaForward+prefix]; ok {
			tail := strings.TrimPrefix(key[len(prefix):], ".")
			if strings.HasPrefix(tail, "()") {
				origin.name += tail
			} else {
				origin.name = luaJoin(origin.name, tail)
			}
			return origin, true
		}
		// A subclass field replaces the inherited value, including its
		// nested fields. Do not look underneath that local declaration.
		if _, own := dep.exports[prefix]; own || prefix == "" {
			break
		}
		prefix = prefix[:max(0, strings.LastIndexAny(prefix, ".("))]
	}
	return binding{}, false
}
