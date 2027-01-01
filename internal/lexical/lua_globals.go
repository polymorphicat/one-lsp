package lexical

import (
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	ts "github.com/tree-sitter/go-tree-sitter"
)

const (
	luaInitialized = "\x00lua-initialized."
	luaDocumented  = "\x00lua-documented."
	luaDelegate    = "\x00lua-delegate."
)

func (l *luaPass) globalValue(s *scope, key string, v *luaValue) *luaValue {
	if !luaMemberName(key) {
		return v
	}
	if v.link.module != "" && v.link.module != qualified && strings.HasSuffix(v.link.name, "()") {
		// Leave the original imported value alone. An explicit global write
		// supplies a second name, not a new path for every use of the module.
		return &luaValue{link: v.link, global: key, assigned: s}
	}
	if v.table != nil {
		v.global = key
	}
	return v
}

type luaInitializer struct {
	scope *scope
	param binding
	name  string
	span  protocol.Range
}

func luaInitName(name string) bool {
	return name == "init" || strings.HasPrefix(name, "init_")
}

func (l *luaPass) initializer(n, params *ts.Node, s *scope) *luaInitializer {
	name := n.ChildByFieldName("name")
	if name == nil || name.Kind() != "dot_index_expression" || params == nil {
		return nil
	}
	id, first := name.ChildByFieldName("field"), params.NamedChild(0)
	if id == nil || !luaInitName(l.text(id)) || first == nil || first.Kind() != "identifier" {
		return nil
	}
	return &luaInitializer{scope: s, param: s.names[l.text(first)], name: l.text(id), span: l.span(id)}
}

// An initializer name alone is insufficient. Record an explicit hand-off
// of the first parameter to a statically imported module function.
func (l *luaPass) noteInitializerCall(arg *ts.Node, fn binding) {
	init := l.installing
	if fn.module == "" || fn.module == qualified || !luaMemberName(fn.name) || init.scope.names[l.text(arg)] != init.param {
		return
	}
	fn.span = init.span
	l.exports[luaDelegate+init.name] = fn
}

// Track _G.service = lib.new(); lib.init_api(service, ...). Both accesses
// must refer to the same literal import and the same unshadowed object.
func (l *luaPass) initializeGlobal(s *scope, fn binding, arg *luaValue) {
	if arg == nil || !luaInitName(fn.name) {
		return
	}
	if arg.link.module == qualified {
		t, ok := l.exports[luaGlobal+arg.link.name]
		if !ok || t.module != "" {
			return
		}
		arg = l.values[t.span]
	}
	if arg != nil && arg.assigned == s && arg.link.module == fn.module {
		arg.initializer = fn.name
	}
}

func (l *luaPass) initializedMember(obj *luaValue, id *ts.Node, link binding) *luaValue {
	name := luaJoin(obj.global, l.text(id))
	key := luaInitialized + name
	origin := binding{module: link.module, name: obj.initializer + "\x00" + link.name}
	if prev, ok := l.exports[key]; ok && prev != origin {
		origin = binding{module: ambiguous}
	}
	l.exports[key] = origin
	l.reference(id, binding{module: qualified, name: key})
	return &luaValue{link: link, global: name, initializer: obj.initializer}
}

// A returned module can expose a value supplied by another library. Search
// for its local field declaration without guessing a source in that library.
// Functions have their own outline entries.
func (f *file) appendLuaFields(out []protocol.SymbolInfo, query string) []protocol.SymbolInfo {
	var declared map[protocol.Range]bool
	for name, target := range f.exports {
		if target.module != "" || target.span == (protocol.Range{}) || !luaMemberName(name) ||
			!protocol.ContainsSymbol(name, query) {
			continue
		}
		if declared == nil {
			declared = make(map[protocol.Range]bool, len(f.outline))
			for _, item := range f.outline {
				declared[item.span] = true
			}
		}
		if declared[target.span] {
			continue
		}
		out = append(out, protocol.SymbolInfo{Name: name, Kind: 8,
			Location: protocol.Location{URI: f.uri, Range: target.span}})
	}
	return out
}

func (f *file) luaFunction(name string) bool {
	t, ok := f.exports[name]
	if !ok || t.module != "" {
		return false
	}
	for _, item := range f.outline {
		if item.span == t.span && (item.kind == 6 || item.kind == 12) {
			return true
		}
	}
	return false
}

func (idx *Index) luaInitializedMember(f *file, key string, imported func(*file, string) *file) protocol.Location {
	origin, ok := f.exports[key]
	if !ok || origin.module == ambiguous {
		return protocol.Location{}
	}
	init, path, ok := strings.Cut(origin.name, "\x00")
	if !ok {
		return protocol.Location{}
	}
	dep := imported(f, origin.module)
	if dep == nil {
		return protocol.Location{}
	}
	// A statically returned member always wins over namespace documentation.
	if _, ok := luaExport(dep, path); ok {
		return idx.resolveWith(f, ref{target: binding{module: origin.module, name: path}}, imported)
	}
	factory, _, _ := strings.Cut(path, "()")
	delegate, ok := dep.exports[luaDelegate+init]
	if !ok || delegate.span != dep.exports[init].span || !dep.luaFunction(factory) {
		return protocol.Location{}
	}
	if helper := imported(dep, delegate.module); helper == nil || !helper.luaFunction(delegate.name) {
		return protocol.Location{}
	}
	// Accept only an unambiguous, explicitly documented full public name.
	name := strings.TrimPrefix(key, luaInitialized)
	loc := idx.lookup(f, name)
	if d := idx.files[protocol.FilePath(loc.URI)]; d != nil {
		if t, ok := d.exports[luaDocumented+name]; ok && t.span == loc.Range {
			return loc
		}
	}
	return protocol.Location{}
}

// A nested global may be installed from a local factory, for example
// app.storage = loader.open(). A literal parent name is necessary in both
// the installation and a documented full path.
func luaInstalledPath(name string) (string, string, bool) {
	last := strings.LastIndexByte(name, '.')
	if last <= 0 || !strings.Contains(name[:last], ".") || !luaMemberName(name[last+1:]) || strings.ContainsAny(strings.TrimSuffix(name[:last], "()"), "()\x00") {
		return "", "", false
	}
	return name[:last], name[last+1:], true
}

func (f *file) luaFactoryAt(t binding) (binding, bool) {
	if f == nil || f.lua == nil || t.module != "" {
		return binding{}, false
	}
	target := f.lua.types[t.span]
	return target, luaImported(target) && strings.HasSuffix(target.name, "()")
}

func (f *file) luaInstalls(name string) bool {
	for key, t := range f.exports {
		if strings.HasPrefix(key, luaGlobal) && lookupName("lua", key) == name {
			if _, ok := f.luaFactoryAt(t); ok {
				return true
			}
		}
	}
	return false
}

func (idx *Index) luaInstalledMember(f *file, receiver, member string, gate protocol.Range, imported func(*file, string) *file) protocol.Location {
	root := idx.root(f.dir)
	if root == "" && len(idx.roots) > 0 {
		return protocol.Location{}
	}
	if loc, unique := idx.memberAt(f, root, luaGlobal+receiver+"."+member, protocol.Location{}); !unique || loc.URI != "" {
		return loc
	}
	parent, unique := idx.memberAt(f, root, luaGlobal+receiver, protocol.Location{})
	if !unique {
		return protocol.Location{}
	}
	if parent.URI == "" {
		return idx.luaPatchMember(f, receiver, member, gate)
	}
	from := idx.files[protocol.FilePath(parent.URI)]
	t, ok := from.luaFactoryAt(binding{span: parent.Range})
	if !ok {
		return protocol.Location{}
	}
	t.name = luaJoin(t.name, member)
	return idx.resolveWith(from, ref{target: t}, imported)
}
