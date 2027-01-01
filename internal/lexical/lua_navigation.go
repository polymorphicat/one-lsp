package lexical

import (
	"context"
	"slices"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

// Types and parent edges retain only source-local spans or literal require
// paths. An imported class is resolved against the current index on each query.
type luaFile struct {
	types    map[protocol.Range]binding
	exported map[string]binding
	bases    map[protocol.Range]binding
	methods  map[protocol.Range]luaMethod
	branches map[protocol.Range]luaBranch
}

type luaMethod struct {
	owner protocol.Range
	name  string
}

func newLuaFile() *luaFile {
	return &luaFile{
		types:    make(map[protocol.Range]binding),
		exported: make(map[string]binding),
		bases:    make(map[protocol.Range]binding),
		methods:  make(map[protocol.Range]luaMethod),
		branches: make(map[protocol.Range]luaBranch),
	}
}

func (l *luaPass) reassign(span protocol.Range, value *luaValue) {
	if l.reassigned == nil {
		l.reassigned = make(map[protocol.Range]bool)
	}
	// A declaration shared by multiple writes has no single proven type.
	l.reassigned[span] = true
	l.values[span] = value
}

func luaImported(link binding) bool {
	return link.module != "" && link.module != qualified && link.module != ambiguous
}

func (v *luaValue) identity() protocol.Range {
	if v.anchor != (protocol.Range{}) {
		return v.anchor
	}
	return v.literal
}

func (v *luaValue) typeSource() binding {
	if v == nil {
		return binding{}
	}
	if luaImported(v.link) {
		return v.link
	}
	if v.table == nil {
		return binding{}
	}
	if v.instance && v.base != nil {
		return binding{span: v.base.identity()}
	}
	return binding{span: v.identity()}
}

func (l *luaPass) navigation(root *luaValue) {
	data := l.file.lua
	seen := make(map[*luaValue]bool)
	record := func(v *luaValue) {
		if v == nil || v.table == nil || seen[v] || v.instance {
			return
		}
		seen[v] = true
		owner := v.identity()
		if owner == (protocol.Range{}) || l.reassigned[owner] {
			return
		}
		if base := v.base.typeSource(); base != (binding{}) && base.span != owner {
			data.bases[owner] = base
		}
		for name, field := range v.table.names {
			fn := l.values[field.span]
			// A shared function alias is not a separate method body.
			if fn != nil && fn.kind == "function" && fn.anchor == field.span && !l.reassigned[field.span] {
				data.methods[field.span] = luaMethod{owner: owner, name: name}
				if alt, ok := data.branches[field.span]; ok {
					data.methods[alt.other] = data.methods[field.span]
				}
			}
		}
	}
	record(root)
	for span, v := range l.values {
		if l.reassigned[span] || span.Start == span.End {
			continue
		}
		if target := v.typeSource(); target != (binding{}) && !l.reassigned[target.span] {
			data.types[span] = target
		}
		record(v)
	}
}

func luaTable(f *file, t binding, imported func(*file, string) *file) protocol.Location {
	for depth := 0; depth < 64 && f != nil && f.lua != nil; depth++ {
		if t.module == "" {
			if t.span != (protocol.Range{}) {
				return protocol.Location{URI: f.uri, Range: t.span}
			}
			break
		}
		if !luaImported(t) {
			break
		}
		f = imported(f, t.module)
		if f == nil || f.lua == nil {
			break
		}
		next, ok := f.lua.exported[t.name]
		if !ok {
			next, ok = luaForwarded(f, t.name)
			if !ok {
				break
			}
		}
		t = next
	}
	return protocol.Location{}
}

// LuaTypeDefinition follows table values independently of the local name's
// declaration. A scalar or unresolved factory result supplies no table.
func (idx *Index) LuaTypeDefinition(uri string, at protocol.Position, load func(string)) []protocol.Location {
	f := idx.files[protocol.FilePath(uri)]
	if r, ok := f.refAt(at); ok && f.lua != nil {
		t := r.target
		if t.module == "" {
			t = f.lua.types[t.span]
		}
		imported := idx.imported
		if load != nil {
			imported = idx.loadModule(load)
		}
		if loc := luaTable(f, t, imported); loc.URI != "" {
			return []protocol.Location{loc}
		}
	}
	return []protocol.Location{}
}

func (idx *Index) luaExtends(f *file, owner protocol.Range, parent protocol.Location) bool {
	for depth := 0; depth < 64 && f != nil && f.lua != nil; depth++ {
		base, ok := f.lua.bases[owner]
		if !ok {
			break
		}
		loc := luaTable(f, base, idx.imported)
		if loc.URI == "" {
			break
		}
		if loc == parent {
			return true
		}
		f, owner = idx.files[protocol.FilePath(loc.URI)], loc.Range
	}
	return false
}

// LuaImplementations returns actual overrides reached through explicit table
// __index edges. Inherited members and unrelated tables contribute no body.
func (idx *Index) LuaImplementations(ctx context.Context, uri string, at protocol.Position) []protocol.Location {
	out := []protocol.Location{}
	defs := idx.Definition(uri, at)
	if len(defs) != 1 {
		return out
	}
	def := defs[0]
	src := idx.files[protocol.FilePath(def.URI)]
	if src == nil || src.lua == nil {
		return out
	}
	method, ok := src.lua.methods[def.Range]
	if !ok {
		return out
	}
	owner := protocol.Location{URI: src.uri, Range: method.owner}
	related := idx.RelatedFiles(protocol.FilePath(uri))
	for path, f := range idx.files {
		if ctx.Err() != nil {
			return nil
		}
		if f.lua == nil || !related(path) {
			continue
		}
		for span, candidate := range f.lua.methods {
			if candidate.name != method.name || f == src && span == def.Range {
				continue
			}
			if idx.luaExtends(f, candidate.owner, owner) {
				out = append(out, protocol.Location{URI: f.uri, Range: span})
			}
		}
	}
	slices.SortFunc(out, func(a, b protocol.Location) int {
		if n := strings.Compare(a.URI, b.URI); n != 0 {
			return n
		}
		return protocol.Compare(a.Range.Start, b.Range.Start)
	})
	return out
}
