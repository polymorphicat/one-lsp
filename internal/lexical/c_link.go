package lexical

import (
	"context"
	"slices"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/footprint"
	"github.com/polymorphicat/one-lsp/internal/indexcache"
	"github.com/polymorphicat/one-lsp/internal/protocol"
	ts "github.com/tree-sitter/go-tree-sitter"
)

// Store source-local facts only. Whether a prototype belongs to a
// definition depends on this session's include graph, including overlays.
type cFile struct {
	opaqueInclude bool
	heads         map[string]cHead
	untyped       []string
}

type cHead struct {
	types          string
	body, internal bool
}

func (c *cFile) size() uint64 {
	n := footprint.Size[cFile]() + footprint.Entries(c.heads) + footprint.Strings(c.untyped)
	for name, head := range c.heads {
		n += uint64(len(name) + len(head.types))
	}
	return n
}

func (c *cFile) save(e *indexcache.Encoder) {
	e.Strings(c.untyped)
	e.Bool(c.opaqueInclude)
	e.Count(len(c.heads))
	for name, head := range c.heads {
		e.Text(name)
		e.Text(head.types)
		e.Bool(head.body)
		e.Bool(head.internal)
	}
}

func restoreC(d *indexcache.Decoder) *cFile {
	c := &cFile{untyped: d.Strings(), opaqueInclude: d.Bool(), heads: map[string]cHead{}}
	for range d.Count(4) {
		c.heads[d.Text()] = cHead{types: d.Text(), body: d.Bool(), internal: d.Bool()}
	}
	return c
}

// Restrict cross-file linking to ordinary declarations with external
// linkage. Strip parameter identifiers, but keep type qualifiers and
// pointer depth. Function pointers, variadic and K&R signatures fail closed.
func (b *builder) cFunction(n, d, id, params *ts.Node) {
	t := n.ChildByFieldName("type")
	if t == nil || d.Kind() != "function_declarator" || id.Kind() != "identifier" ||
		d.ChildByFieldName("declarator") == nil || d.ChildByFieldName("declarator").Id() != id.Id() ||
		n.HasError() || n.Parent() == nil || (n.Parent().Kind() != "translation_unit" && n.Parent().Kind() != "preproc_ifdef") ||
		params.NamedChildCount() > 128 || int(params.EndByte()-n.StartByte()) > 4096 {
		return
	}
	prefix := strings.Join(strings.Fields(string(b.src[n.StartByte():t.StartByte()])), " ")
	switch prefix {
	case "static", "static inline", "inline static":
		if n.Kind() == "function_definition" {
			b.c.heads[b.text(id)] = cHead{body: true, internal: true}
		}
		return
	case "", "extern":
	default:
		return
	}
	types := []string{b.text(t)}
	for i := uint(0); i < params.NamedChildCount(); i++ {
		p := params.NamedChild(i)
		if p.IsExtra() {
			continue
		}
		if p.Kind() != "parameter_declaration" {
			return
		}
		typ := nativeParameterType(b.src, p)
		if typ == "" {
			return
		}
		types = append(types, typ)
	}
	b.c.heads[b.text(id)] = cHead{types: strings.Join(types, "\x00"), body: n.Kind() == "function_definition"}
}

func cFunctionAt(f *file, span protocol.Range) (string, cHead) {
	if f != nil && f.c != nil && !f.partial {
		for name, head := range f.c.heads {
			if exp := f.exports[name]; !head.internal && exp.module == "" && exp.span == span {
				return name, head
			}
		}
	}
	return "", cHead{}
}

func (idx *Index) cPrototype(f *file, name string, head cHead) (protocol.Location, bool) {
	if !head.body {
		return protocol.Location{}, false
	}
	var loc protocol.Location
	lookup := nativeLookup{Index: idx}
	// A conflicting export has no single source position. Keep all of
	// its possible edges so it cannot hide a competing body.
	visible := len(f.imports)
	if exp := f.exports[name]; exp.module == "" {
		visible = f.visibleImports(exp.span.Start)
	}
	headers := lookup.headersThrough(f, visible)
	for _, h := range headers[1:] {
		exp, ok := h.exports[name]
		if !ok {
			continue
		}
		if loc.URI != "" || h.partial || h.c == nil || exp.module != "" || h.c.heads[name] != (cHead{types: head.types}) {
			return protocol.Location{}, false
		}
		if !lookup.definiteHeader(f, h, visible, headers) {
			return protocol.Location{}, false
		}
		loc = protocol.Location{URI: h.uri, Range: exp.span}
	}
	return loc, loc.URI != ""
}

// Declaration prefers a matching included prototype. Without a separate
// declaration the definition itself is a valid declaration.
func (idx *Index) Declaration(uri string, at protocol.Position) []protocol.Location {
	defs := idx.Definition(uri, at)
	if len(defs) == 1 {
		f := idx.files[protocol.FilePath(defs[0].URI)]
		if name, head := cFunctionAt(f, defs[0].Range); name != "" {
			if prototype, ok := idx.cPrototype(f, name, head); ok {
				return []protocol.Location{prototype}
			}
		}
	}
	return defs
}

// CBody resolves a prototype before consulting reverse include edges.
// Keep the prototype's identity for declarations, references and edits.
// A failed search leaves a definition at the visible prototype but does
// not turn that prototype into an implementation.
func (idx *Index) CBody(ctx context.Context, uri string, at protocol.Position, load func(header, name string) bool) (protocol.Location, bool) {
	if ctx != nil && ctx.Err() != nil {
		return protocol.Location{}, false
	}
	defs := idx.Definition(uri, at)
	if len(defs) != 1 {
		return protocol.Location{}, false
	}
	path := protocol.FilePath(defs[0].URI)
	name, head := cFunctionAt(idx.files[path], defs[0].Range)
	if name == "" || head.body || load != nil && !load(path, name) {
		return protocol.Location{}, false
	}
	loc := idx.cImplementation(ctx, defs[0], name, head)
	return loc, loc.URI != ""
}

// The reverse search is only needed when starting at an included
// prototype. Reject competing bodies instead of picking a map iteration.
func (idx *Index) cReferenceGroup(ctx context.Context, defs []protocol.Location) []protocol.Location {
	path := protocol.FilePath(defs[0].URI)
	f := idx.files[path]
	name, head := cFunctionAt(f, defs[0].Range)
	if name == "" {
		return defs
	}
	if head.body {
		if proto, ok := idx.cPrototype(f, name, head); ok {
			return append(defs, proto)
		}
		return defs
	}
	if match := idx.cImplementation(ctx, defs[0], name, head); match.URI != "" {
		return append(defs, match)
	}
	return defs
}

func (idx *Index) cImplementation(ctx context.Context, declaration protocol.Location, name string, head cHead) protocol.Location {
	related := idx.RelatedFiles(protocol.FilePath(declaration.URI))
	var match protocol.Location
	for other, g := range idx.files {
		if ctx != nil && ctx.Err() != nil {
			return protocol.Location{}
		}
		if g.c == nil || g.partial || g.c.heads[name] != (cHead{types: head.types, body: true}) || !related(other) {
			continue
		}
		if proto, ok := idx.cPrototype(g, name, g.c.heads[name]); ok && proto == declaration {
			if match.URI != "" || g.exports[name].module != "" {
				return protocol.Location{}
			}
			match = protocol.Location{URI: g.uri, Range: g.exports[name].span}
		}
	}
	return match
}

// Even a rename starting at an unconditional declaration must account for
// hidden callers and paths that depend on a missing build variable.
func (idx *Index) knownNativeRename(ctx context.Context, target *file, old, next string) bool {
	related := idx.RelatedFiles(protocol.FilePath(target.uri))
	lookup := nativeLookup{Index: idx, edges: map[*file][]*file{}}
	for path, f := range idx.files {
		if ctx.Err() != nil {
			return false
		}
		if f.nativeDirectives == nil || !related(path) {
			continue
		}
		_, oldUnknown := slices.BinarySearch(f.pending, old)
		_, newUnknown := slices.BinarySearch(f.pending, next)
		if oldUnknown || newUnknown {
			return false
		}
		if !hasOptionalInclude(f) {
			continue
		}
		headers := lookup.headers(f)
		if slices.Contains(headers, target) && !lookup.definiteHeader(f, target, len(f.imports), headers) {
			return false
		}
	}
	return true
}

// Internal linkage is translation-unit local. An unrelated header with
// the same helper is harmless only when no includer can see both. Reverse
// reachability marks every includer once, then walk their dependencies
// once to catch transitive collisions with either the old or new name.
func (idx *Index) isolatedCFunction(ctx context.Context, target *file, old, next string) bool {
	related := idx.RelatedFiles(protocol.FilePath(target.uri))
	edges := nativeLookup{Index: idx, edges: map[*file][]*file{}}
	parents := map[*file][]*file{}
	for name, f := range idx.files {
		if !related(name) {
			continue
		}
		if ctx.Err() != nil || f.partial || f.c == nil || f.c.opaqueInclude {
			return false
		}
		deps := edges.includes(f)
		if len(deps) != len(f.imports) {
			return false
		}
		for _, dep := range deps {
			parents[dep] = append(parents[dep], f)
		}
	}
	seen := map[*file]bool{target: true}
	queue := []*file{target}
	walk := func(graph map[*file][]*file) bool {
		for i := 0; i < len(queue); i++ {
			if ctx.Err() != nil {
				return false
			}
			for _, dep := range graph[queue[i]] {
				if !seen[dep] {
					seen[dep] = true
					queue = append(queue, dep)
				}
			}
		}
		return true
	}
	if !walk(parents) || !walk(edges.edges) {
		return false
	}
	for _, f := range queue[1:] {
		if _, ok := f.exports[old]; ok {
			return false
		}
		if _, ok := f.exports[next]; ok {
			return false
		}
	}
	return true
}
