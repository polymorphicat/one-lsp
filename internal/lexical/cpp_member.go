package lexical

import (
	"bytes"
	"context"
	"slices"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	ts "github.com/tree-sitter/go-tree-sitter"
)

// A recovering translation unit can still contain an intact, explicitly
// typed receiver. Resolve only a unique public field or zero-argument
// method, never an overload, inferred object or implicit conversion.
// These results do not authorize rename.
func (idx *Index) cppDirectMember(ctx context.Context, f *file, at protocol.Position, read func(string) []byte, methods bool) protocol.Location {
	q := cppCompletion{nativeLookup: nativeLookup{Index: idx, edges: map[*file][]*file{}}, ctx: ctx, budget: 64}
	defer q.close()
	u := &cppUnit{file: f, src: read(protocol.FilePath(f.uri))}
	q.units = append(q.units, u)
	if len(u.src) > 4<<20 {
		return protocol.Location{}
	}
	off, ok := protocol.Offset(string(u.src), at)
	if !ok || off >= len(u.src) {
		return protocol.Location{}
	}
	root := q.parse(u)
	if root == nil {
		return protocol.Location{}
	}
	id := root.NamedDescendantForByteRange(uint(off), uint(off+1))
	if id == nil || id.Kind() != "field_identifier" || id.Parent() == nil || id.Parent().Kind() != "field_expression" || unknownNativeCondition(id, u.src, nil) {
		return protocol.Location{}
	}
	field := id.Parent()
	parent := field.Parent()
	called := parent != nil && parent.Kind() == "call_expression"
	if called {
		fn, args := parent.ChildByFieldName("function"), parent.ChildByFieldName("arguments")
		if fn == nil || fn.Id() != field.Id() || !methods || args == nil || args.NamedChildCount() != 0 || args.HasError() {
			return protocol.Location{}
		}
	}
	receiver := field.ChildByFieldName("argument")
	if receiver == nil || receiver.Kind() != "identifier" || field.HasError() {
		return protocol.Location{}
	}
	typ := cppReceiver(q.receiverVariable(u, receiver, false), u.text(field.ChildByFieldName("operator")))
	typ, constant := strings.CutPrefix(typ, "const ")
	record, _, _ := strings.Cut(strings.TrimPrefix(typ, "::"), "<")
	if record == "" || len(typ) > 512 {
		return protocol.Location{}
	}
	visible := f.visibleImports(at)
	headers := q.headersThrough(f, visible)
	if !q.collectRecords(headers[1:], record, u.text(id), read) {
		return protocol.Location{}
	}
	c := q.record(record)
	if c.node == nil || c.node.Kind() == "alias_declaration" || c.u.file == f && c.node.StartByte() >= uint(off) {
		return protocol.Location{}
	}
	if !q.definiteHeader(f, c.u.file, visible, headers) {
		return protocol.Location{}
	}
	return c.directMember(u.text(id), constant, called)
}

func (q *cppCompletion) collectRecords(headers []*file, record, name string, read func(string) []byte) bool {
	if i := strings.LastIndex(record, "::"); i >= 0 {
		record = record[i+2:]
	}
	leaf := []byte(record)
	size := len(q.units[0].src)
	for _, h := range headers {
		if q.ctx != nil && q.ctx.Err() != nil {
			return false
		}
		data := read(protocol.FilePath(h.uri))
		size += len(data)
		if data == nil || size > 4<<20 {
			return false
		}
		if !bytes.Contains(data, leaf) {
			continue
		}
		if len(q.units) >= 96 {
			return false
		}
		if _, unknown := slices.BinarySearch(h.pending, name); unknown {
			return false
		}
		q.units = append(q.units, &cppUnit{file: h, src: data})
	}
	return true
}

func (c cppRecord) directMember(name string, constant, called bool) protocol.Location {
	var match protocol.Location
	all := c.publicFields(constant, func(id, d, decl *ts.Node, kind int) {
		if c.u.text(id) != name || (kind == 2) != called || decl.HasError() {
			return
		}
		if called {
			params := d.ChildByFieldName("parameters")
			if params == nil || params.NamedChildCount() != 0 || cppChildKind(d, "ref_qualifier") || cppChildKind(d, "requires_clause") || decl.Parent().Kind() == "template_declaration" {
				return
			}
		}
		match = protocol.Location{URI: c.u.uri, Range: c.u.span(id)}
	})
	if all[name] != 1 {
		return protocol.Location{}
	}
	return match
}
