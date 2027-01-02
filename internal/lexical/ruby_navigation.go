package lexical

import (
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

// The first hop sees the require_relative calls preceding this use. A loaded
// dependency has already executed all its unconditional top-level requires.
// Keep the shared file immutable when the cursor sees only part of the list.
func (f *file) rubyVisible(at protocol.Position) *file {
	if len(f.imports) == 0 {
		return f
	}
	visible := 0
	for _, r := range f.refs {
		if r.target.module == "" || r.target.name != "" || r.target.module == ambiguous {
			continue
		}
		if protocol.Compare(r.span.Start, at) > 0 {
			break
		}
		visible++
		if visible == len(f.imports) {
			return f
		}
	}
	view := *f
	view.imports = f.imports[:visible]
	return &view
}

// Resolve the first constant before choosing a member. If a nearer
// constant exists but lacks the method, an outer method is not a match.
func (idx *Index) rubyLookup(start *file, at protocol.Position, key string) (string, string) {
	bare, constructed := strings.CutPrefix(key, rubyConstructed)
	split := strings.LastIndexByte(bare, 0)
	if split < 0 {
		return rubyReceiver(key)
	}
	name := bare[split+1:]
	head, _, _ := strings.Cut(name, ".")
	head = strings.TrimSuffix(head, "#")
	for space := range strings.SplitSeq(bare[:split], "\x00") {
		if !idx.rubyDefined(start, at, space+"."+head) {
			continue
		}
		name = space + "." + name
		break
	}
	if constructed {
		name = rubyConstructed + name
	}
	return rubyReceiver(name)
}

func (idx *Index) rubyDefined(start *file, at protocol.Position, key string) bool {
	if _, ok := start.exports[key]; ok {
		return true
	}
	for dep := range idx.includes(start.rubyVisible(at)) {
		if _, ok := dep.exports[key]; ok {
			return true
		}
	}
	return false
}

func (idx *Index) rubyIncluded(start *file, name string, at protocol.Position) protocol.Location {
	name, constructor := idx.rubyLookup(start, at, name)
	var found protocol.Location
	visit := func(f *file) bool {
		if _, overridden := f.exports[constructor]; overridden {
			return false
		}
		if t, ok := f.exports[name]; ok {
			if t.module != "" || found.URI != "" {
				return false
			}
			found = protocol.Location{URI: f.uri, Range: t.span}
		}
		return true
	}
	if !visit(start) {
		return protocol.Location{}
	}
	for dep := range idx.includes(start.rubyVisible(at)) {
		if !visit(dep) {
			return protocol.Location{}
		}
	}
	return found
}

// A uniquely resolved method body is its own implementation. A constant,
// parameter, field, or require target cannot stand in for one.
func (idx *Index) RubyImplementation(uri string, at protocol.Position) []protocol.Location {
	defs := idx.Definition(uri, at)
	if len(defs) != 1 {
		return nil
	}
	f := idx.files[protocol.FilePath(defs[0].URI)]
	if f == nil || f.lang != "ruby" {
		return nil
	}
	body := func(items []symbol) bool {
		for _, item := range items {
			if item.span == defs[0].Range && (item.kind == 6 || item.kind == 12) {
				return true
			}
		}
		return false
	}
	if body(f.outline) {
		return defs
	}
	for _, group := range f.members {
		if body(group.items) {
			return defs
		}
	}
	return nil
}

func (idx *Index) suggestRuby(f *file, u use, items *suggestions) {
	if u.member == "" {
		for s := u.scope; s != nil; s = s.parent {
			for name, t := range s.names {
				if t.module == "" && protocol.Compare(t.span.Start, u.span.Start) <= 0 {
					if _, exported := f.exports[name]; !exported {
						items.add(name, "local", 6)
					}
				}
			}
		}
	}
	prefix, constructor := idx.rubyLookup(f, u.span.Start, u.name)
	origins := map[string]string{}
	collect := func(dep *file) bool {
		if _, overridden := dep.exports[constructor]; overridden {
			return false
		}
		for key, t := range dep.exports {
			name, ok := strings.CutPrefix(key, prefix)
			if !ok || strings.ContainsAny(name, ".#@") || !strings.HasPrefix(name, items.prefix) {
				continue
			}
			if _, duplicate := origins[name]; duplicate || t.module != "" {
				origins[name] = ""
			} else {
				origins[name] = dep.uri
			}
		}
		return true
	}
	if !collect(f) {
		return
	}
	for dep := range idx.includes(f.rubyVisible(u.span.Start)) {
		if !collect(dep) {
			return
		}
	}
	for name, origin := range origins {
		if origin != "" {
			kind := 2
			if u.name == "" {
				kind = 21
			}
			items.add(name, origin, kind)
		}
	}
}
