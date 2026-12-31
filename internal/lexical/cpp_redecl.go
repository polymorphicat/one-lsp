package lexical

import (
	"bytes"
	"context"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	"github.com/polymorphicat/one-lsp/internal/syntax"
	ts "github.com/tree-sitter/go-tree-sitter"
)

// A forward declaration and an inline definition can share the same
// export key. Re-read that header and prove which declarations belong
// together. Never choose one of two competing include paths.
func (idx *Index) cppRedeclaration(ctx context.Context, f *file, r ref, read func(string) []byte) protocol.Location {
	at := r.span.Start
	arity, ok := f.arity(at)
	if !ok || r.target.module != included && !arity.template {
		return protocol.Location{}
	}
	q := cppMemberLookup{
		cppCompletion: cppCompletion{nativeLookup: nativeLookup{Index: idx, edges: map[*file][]*file{}}, ctx: ctx, budget: 128},
		visible:       f.visibleImports(at),
	}
	defer q.close()
	u := &cppUnit{file: f, src: read(protocol.FilePath(f.uri))}
	q.units = []*cppUnit{u}
	if len(u.src) > 4<<20 {
		return protocol.Location{}
	}
	q.hints = q.projection(u, q.visible, read)
	q.headers = q.hints.files
	id := q.identifierAt(u, at)
	if id == nil || id.Kind() != "identifier" || id.Parent() == nil || unknownNativeCondition(id, u.src, nil) {
		return protocol.Location{}
	}
	call := cppCall{id: id, name: u.text(id)}
	callee := id
	if t := id.Parent(); t.Kind() == "template_function" {
		types := t.ChildByFieldName("arguments")
		if types == nil || types.NamedChildCount() != 1 || types.NamedChild(0).Kind() != "type_descriptor" || types.HasError() {
			return protocol.Location{}
		}
		call.explicit = u.text(types.NamedChild(0))
		callee = t
	}
	callee = nativeQualifiedName(callee)
	site := callee.Parent()
	if site == nil || site.Kind() != "call_expression" || site.HasError() {
		return protocol.Location{}
	}
	args := site.ChildByFieldName("arguments")
	if args == nil || args.NamedChildCount() > 64 {
		return protocol.Location{}
	}
	for i := uint(0); i < args.NamedChildCount(); i++ {
		arg := args.NamedChild(i)
		if !arg.IsExtra() {
			call.args = append(call.args, q.argumentType(arg, 0))
		}
	}
	use := f.nativeUse(r)
	if r.target.module == "" {
		use.name = call.name
		use.scope = u.enclosingNamespace(id)
	}
	key, h := q.declarationHeader(use)
	if h == nil {
		return protocol.Location{}
	}
	dst := &cppUnit{file: h, src: q.hints.source(h)}
	if dst.src == nil {
		return protocol.Location{}
	}
	q.units = append(q.units, dst)
	return q.matchHeader(dst, key, call, args)
}

func (q *cppCompletion) identifierAt(u *cppUnit, at protocol.Position) *ts.Node {
	off, ok := protocol.Offset(string(u.src), at)
	if !ok || off >= len(u.src) {
		return nil
	}
	root := q.parse(u)
	if root == nil {
		return nil
	}
	return root.NamedDescendantForByteRange(uint(off), uint(off+1))
}

func (q *cppMemberLookup) declarationHeader(use nativeUse) (string, *file) {
	for key := range use.names() {
		var found *file
		for _, h := range q.headers[1:] {
			if _, ok := h.exports[key]; !ok {
				continue
			}
			if found != nil {
				return "", nil
			}
			found = h
		}
		if found != nil {
			if !q.definiteHeader(q.units[0].file, found, q.visible, q.headers) {
				return "", nil
			}
			return key, found
		}
	}
	return "", nil
}

func (q *cppMemberLookup) matchHeader(u *cppUnit, key string, call cppCall, args *ts.Node) protocol.Location {
	rec := q.record(key)
	var body, decl protocol.Location
	var signature string
	count := 0
	repaired := false
	for _, sym := range u.outline {
		if sym.name != key {
			continue
		}
		q.budget--
		if q.budget < 0 || q.ctx != nil && q.ctx.Err() != nil {
			return protocol.Location{}
		}
		id := q.identifierAt(u, sym.span.Start)
		if id == nil || u.text(id) != call.name || unknownNativeCondition(id, u.src, nil) {
			return protocol.Location{}
		}
		parent := id.Parent()
		if parent == nil {
			return protocol.Location{}
		}
		if rec.node != nil && rec.u == u && (parent.Kind() == "class_specifier" || parent.Kind() == "struct_specifier" || rec.node.StartByte() <= id.StartByte() && id.EndByte() <= rec.node.EndByte()) {
			continue
		}
		if parent.Kind() != "function_declarator" || parent.HasError() {
			return protocol.Location{}
		}
		container := parent.Parent()
		if container == nil || container.Parent() == nil {
			return protocol.Location{}
		}
		template := container.Parent().Kind() == "template_declaration"
		if !template && call.explicit != "" {
			continue
		}
		if template && call.explicit == "" {
			return protocol.Location{}
		}
		fn := u.signature(parent)
		if fn == nil || fn.unavailable || fn.unsupported || fn.owner != "" || fn.namespace+fn.name != key {
			return protocol.Location{}
		}
		if template {
			if _, ok := fn.match(call); !ok {
				continue
			}
		} else if len(fn.types) != len(call.args) || !u.compatibleArguments(parent.ChildByFieldName("parameters"), args) {
			return protocol.Location{}
		}
		if fn.result == "friend" {
			result := u.friendResult(container, id)
			if result == "" {
				return protocol.Location{}
			}
			fn.result = result
			repaired = true
		}
		idkey := u.callSignature(fn.result, parent.ChildByFieldName("parameters"))
		if idkey == "" {
			return protocol.Location{}
		}
		if count != 0 && signature != idkey {
			return protocol.Location{}
		}
		signature = idkey
		count++
		if container.Kind() == "function_definition" {
			if body.URI != "" {
				return protocol.Location{}
			}
			body = fn.loc
		} else if container.Kind() == "declaration" {
			decl = fn.loc
		} else {
			return protocol.Location{}
		}
	}
	if body.URI != "" {
		return body
	}
	if count == 1 && !repaired {
		return decl
	}
	if count == 0 && rec.node != nil && rec.u == u && rec.constructible(call, args) {
		return protocol.Location{URI: u.uri, Range: u.span(rec.node.ChildByFieldName("name"))}
	}
	return protocol.Location{}
}

// A conditional class attribute can leave its friend declaration at
// namespace scope in a recovering tree. Parse the isolated declaration
// without the friend keyword. It can only corroborate an actual definition
// with the same signature, never become a navigation target by itself.
func (u *cppUnit) friendResult(decl, id *ts.Node) string {
	if decl.Kind() != "declaration" || decl.EndByte()-decl.StartByte() > 4096 {
		return ""
	}
	src := u.src[decl.StartByte():decl.EndByte()]
	off := int(id.StartByte() - decl.StartByte())
	if off < len("friend ") || string(src[:len("friend")]) != "friend" {
		return ""
	}
	src = src[len("friend"):]
	var result string
	syntax.AtNode(src, Grammar("unit.cpp"), off-len("friend"), func(n *ts.Node) {
		if n.Kind() != "identifier" || n.Parent() == nil || n.Parent().Kind() != "function_declarator" {
			return
		}
		d := n.Parent().Parent()
		if d != nil && d.Kind() == "declaration" && !d.HasError() && d.ChildByFieldName("type") != nil {
			result = d.ChildByFieldName("type").Utf8Text(src)
		}
	})
	return result
}

// When an expression names the class itself, navigate to its definition.
// A hidden, deleted or incompatible constructor cannot justify the jump.
func (c cppRecord) constructible(call cppCall, args *ts.Node) bool {
	if c.node.Kind() != "struct_specifier" && c.node.Kind() != "class_specifier" {
		return false
	}
	template := c.node.Parent()
	if call.explicit != "" {
		if template == nil || template.Kind() != "template_declaration" || c.u.templateParameter(template) == "" {
			return false
		}
	} else if template != nil && template.Kind() == "template_declaration" {
		return false
	}
	body := c.node.ChildByFieldName("body")
	public, seen, matched := c.node.Kind() == "struct_specifier", false, false
	for i := uint(0); i < body.NamedChildCount(); i++ {
		decl := body.NamedChild(i)
		switch decl.Kind() {
		case "access_specifier":
			public = c.u.text(decl) == "public"
			continue
		case "preproc_if", "preproc_ifdef":
			if c.conditionalMember(call.name) {
				return false
			}
			public = false
			continue
		case "template_declaration":
			if decl.NamedChildCount() == 0 {
				return false
			}
			decl = decl.NamedChild(decl.NamedChildCount() - 1)
		}
		id, params := declarator(decl.ChildByFieldName("declarator"))
		if id == nil || params == nil || c.u.text(id) != call.name {
			continue
		}
		seen = true
		if excludedArity(params, args) {
			continue
		}
		if !public || params.HasError() || cppChildKind(decl, "delete_method_clause") {
			return false
		}
		if c.u.compatibleArguments(params, args) {
			matched = true
		}
	}
	return matched || !seen && args.NamedChildCount() == 0
}

func (u *cppUnit) callSignature(result string, params *ts.Node) string {
	if params == nil || params.HasError() || result == "" || params.NamedChildCount() > 128 {
		return ""
	}
	parts := []string{result}
	for i := uint(0); i < params.NamedChildCount(); i++ {
		typ := u.prototypeParameter(params.NamedChild(i))
		if typ == "" {
			return ""
		}
		parts = append(parts, typ)
	}
	return strings.Join(parts, "\x00")
}

func (idx *Index) cppAcceptCall(ctx context.Context, f *file, r ref, loc protocol.Location, read func(string) []byte) bool {
	if _, ok := f.arity(r.span.Start); !ok {
		return true
	}
	h := idx.files[protocol.FilePath(loc.URI)]
	if h == nil {
		return false
	}
	for _, s := range h.outline {
		if s.span != loc.Range {
			continue
		}
		if s.kind == 5 {
			return idx.cppRedeclaration(ctx, f, r, read) == loc
		}
		if s.kind == 12 && h.partial {
			u := cppUnit{file: h, src: read(protocol.FilePath(h.uri))}
			return !idx.conflictingFriend(ctx, &u, s)
		}
		break
	}
	return true
}

// Recovery can place a friend inside a spurious compound statement,
// so it has no exported binding. Check that it does not contradict the
// namespace function before trusting that otherwise unique export.
func (idx *Index) conflictingFriend(ctx context.Context, u *cppUnit, s symbol) bool {
	if len(u.src) == 0 || len(u.src) > 4<<20 {
		return true
	}
	if !bytes.Contains(u.src, []byte("friend")) {
		return false
	}
	name := s.name
	if i := strings.LastIndex(name, "::"); i >= 0 {
		name = name[i+2:]
	}
	q := cppCompletion{nativeLookup: nativeLookup{Index: idx}, ctx: ctx}
	var target *ts.Node
	for off, limit := 0, 256; off < len(u.src); {
		i := bytes.Index(u.src[off:], []byte("friend"))
		if i < 0 {
			break
		}
		off += i + len("friend")
		limit--
		if limit < 0 {
			return true
		}
		end := min(len(u.src), off+4096)
		tail, _, _ := bytes.Cut(u.src[off:end], []byte(";"))
		if !bytes.Contains(tail, []byte(name)) {
			continue
		}
		if target == nil {
			target = q.identifierAt(u, s.span.Start)
			if u.tree != nil {
				defer u.tree.Close()
			}
			if target == nil || target.Parent() == nil {
				return true
			}
		}
		tok := u.tree.RootNode().NamedDescendantForByteRange(uint(off-len("friend")), uint(off))
		if tok == nil || tok.Kind() != "type_identifier" || u.text(tok) != "friend" {
			continue
		}
		decl := tok.Parent()
		if decl == nil || decl.Kind() != "declaration" || unknownNativeCondition(decl, u.src, nil) {
			continue
		}
		id, params := declarator(decl.ChildByFieldName("declarator"))
		if id == nil || u.text(id) != name || u.enclosingNamespace(id) != u.enclosingNamespace(target) {
			continue
		}
		fn := u.signature(target.Parent())
		if fn == nil {
			return true
		}
		candidate := u.callSignature(u.friendResult(decl, id), params)
		if candidate == "" || candidate != u.callSignature(fn.result, target.Parent().ChildByFieldName("parameters")) {
			return true
		}
	}
	return false
}
