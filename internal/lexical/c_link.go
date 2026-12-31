package lexical

import (
	"context"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/footprint"
	"github.com/polymorphicat/one-lsp/internal/indexcache"
	"github.com/polymorphicat/one-lsp/internal/protocol"
	ts "github.com/tree-sitter/go-tree-sitter"
)

// Store source-local facts only. Whether a prototype belongs to a
// definition depends on this session's include graph, including overlays.
type cFile struct {
	includeLines []uint32
	heads        map[string]cHead
	untyped      []string
}

type cHead struct {
	types string
	body  bool
}

func (c *cFile) size() uint64 {
	n := footprint.Size[cFile]() + footprint.Slice(c.includeLines) + footprint.Entries(c.heads) + footprint.Strings(c.untyped)
	for name, head := range c.heads {
		n += uint64(len(name) + len(head.types))
	}
	return n
}

func (c *cFile) save(e *indexcache.Encoder) {
	e.Strings(c.untyped)
	e.Count(len(c.includeLines))
	for _, line := range c.includeLines {
		e.Int(int(line))
	}
	e.Count(len(c.heads))
	for name, head := range c.heads {
		e.Text(name)
		e.Text(head.types)
		e.Bool(head.body)
	}
}

func restoreC(d *indexcache.Decoder) *cFile {
	c := &cFile{untyped: d.Strings(), heads: map[string]cHead{}}
	for range d.Count(1) {
		c.includeLines = append(c.includeLines, uint32(d.Int()))
	}
	for range d.Count(3) {
		c.heads[d.Text()] = cHead{types: d.Text(), body: d.Bool()}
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
	if prefix := strings.TrimSpace(string(b.src[n.StartByte():t.StartByte()])); prefix != "" && prefix != "extern" {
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
		end := p.EndByte()
		param := p.ChildByFieldName("declarator")
		for param != nil && param.Kind() == "pointer_declarator" {
			param = param.ChildByFieldName("declarator")
		}
		if param != nil {
			if param.Kind() != "identifier" {
				return
			}
			end = param.StartByte()
		}
		types = append(types, strings.Join(strings.Fields(string(b.src[p.StartByte():end])), " "))
	}
	b.c.heads[b.text(id)] = cHead{types: strings.Join(types, "\x00"), body: n.Kind() == "function_definition"}
}

func cFunctionAt(f *file, span protocol.Range) (string, cHead) {
	if f != nil && f.c != nil && !f.partial {
		for name, head := range f.c.heads {
			if exp := f.exports[name]; exp.module == "" && exp.span == span {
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
	for _, h := range (nativeLookup{Index: idx}).headers(f)[1:] {
		exp, ok := h.exports[name]
		if !ok {
			continue
		}
		if loc.URI != "" || h.partial || h.c == nil || exp.module != "" || h.c.heads[name] != (cHead{types: head.types}) {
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
	related := idx.RelatedFiles(path)
	var match protocol.Location
	for other, g := range idx.files {
		if ctx.Err() != nil {
			return nil
		}
		if g.c == nil || g.partial || g.c.heads[name] != (cHead{types: head.types, body: true}) || !related(other) {
			continue
		}
		if proto, ok := idx.cPrototype(g, name, g.c.heads[name]); ok && proto == defs[0] {
			if match.URI != "" || g.exports[name].module != "" {
				return defs
			}
			match = protocol.Location{URI: g.uri, Range: g.exports[name].span}
		}
	}
	if match.URI != "" {
		return append(defs, match)
	}
	return defs
}
