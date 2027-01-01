package lexical

import (
	"bytes"
	"slices"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	ts "github.com/tree-sitter/go-tree-sitter"
)

// Refine an otherwise unknown argument only after the call has bound to
// one prototype. These facts are local to the request. They cannot make
// an ambiguous overload unique or authorize a rename.
func (q *cppCompletion) bodyArgumentTypes(u *cppUnit, args *ts.Node, types []string, read func(string) []byte, load CPPBodySearch) {
	if len(types) > 16 || !slices.Contains(types, "") || int(args.NamedChildCount()) != len(types) {
		return
	}
	if load != nil {
		needed := false
		for i, typ := range types {
			if typ == "" && u.needsArgumentHeaders(args.NamedChild(uint(i))) {
				needed = true
				break
			}
		}
		if !needed || !load(protocol.FilePath(u.uri), "", CPPArgumentHeaders) {
			return
		}
	}
	lookup := cppMemberLookup{
		cppCompletion: cppCompletion{nativeLookup: nativeLookup{Index: q.Index}, ctx: q.ctx, budget: 64, units: []*cppUnit{u}},
		loaded:        map[*file]bool{}, site: args, visible: u.visibleImports(u.span(args).Start),
	}
	lookup.hints = lookup.projection(u, lookup.visible, read)
	lookup.headers = lookup.hints.files
	defer func() {
		// The calling view owns the caller's tree.
		lookup.units = lookup.units[1:]
		lookup.close()
	}()
	for i, typ := range types {
		if typ != "" || q.ctx != nil && q.ctx.Err() != nil {
			continue
		}
		n := args.NamedChild(uint(i))
		switch n.Kind() {
		case "field_expression":
			types[i] = lookup.scalarField(u, n)
		case "call_expression":
			types[i] = lookup.scalarCall(u, n)
		case "identifier":
			if lookup.errorNumber(u, n) {
				types[i] = "int"
			}
		}
	}
}

func (u *cppUnit) needsArgumentHeaders(n *ts.Node) bool {
	switch n.Kind() {
	case "identifier":
		return standardErrorNumber(u.text(n))
	case "field_expression":
		x := n.ChildByFieldName("argument")
		return x != nil && x.Kind() == "identifier"
	case "call_expression":
		f, args := n.ChildByFieldName("function"), n.ChildByFieldName("arguments")
		return f != nil && f.Kind() == "identifier" && args != nil && args.NamedChildCount() == 0
	}
	return false
}

func (q *cppMemberLookup) macroShadow(u *cppUnit, id *ts.Node) bool {
	name := u.text(id)
	if flags := q.flagsFor(protocol.FilePath(u.uri)); flags != nil {
		if macro, ok := flags.macros[name]; ok && (macro.defined || macro.unknown) {
			return true
		}
	}
	return slices.ContainsFunc(q.headers, func(h *file) bool { return h.declaresMacro(name) })
}

func (q *cppMemberLookup) scalarField(u *cppUnit, n *ts.Node) string {
	receiver, field := n.ChildByFieldName("argument"), n.ChildByFieldName("field")
	if receiver == nil || receiver.Kind() != "identifier" || field == nil || field.Kind() != "field_identifier" {
		return ""
	}
	decl, _ := u.receiverDeclaration(receiver)
	if decl == nil || decl.ChildByFieldName("type") == nil || q.macroShadow(u, receiver) || q.macroShadow(u, field) {
		return ""
	}
	owner := cppReceiver(q.objectType(u, receiver, 0), u.text(n.ChildByFieldName("operator")))
	owner, constant := strings.CutPrefix(owner, "const ")
	// For a local type in an unnamed namespace the leading :: is part
	// of the indexed owner. Only an explicit global qualifier is stripped.
	if decl.ChildByFieldName("type").Kind() == "qualified_identifier" {
		owner = strings.TrimPrefix(owner, "::")
	}
	if owner == "" || strings.Contains(owner, "<") {
		return ""
	}
	m := q.resolveAccess(owner, cppAccess{name: u.text(field), receiver: receiver, constant: constant}, n.StartByte())
	if m.kind != 5 || m.d.Kind() != "field_identifier" {
		return ""
	}
	return m.owner.scalarType(m.decl)
}

func (c cppRecord) scalarType(decl *ts.Node) string {
	typ := decl.ChildByFieldName("type")
	if typ == nil || c.u.qualifier(decl, "volatile") || decl.HasError() {
		return ""
	}
	switch typ.Kind() {
	case "primitive_type", "sized_type_specifier":
		return c.u.text(typ)
	}
	return ""
}

// A variable or member can itself be callable. For now require a single
// public operator() with no parameters and an explicit scalar return.
func (q *cppMemberLookup) scalarCall(u *cppUnit, call *ts.Node) string {
	id, args := call.ChildByFieldName("function"), call.ChildByFieldName("arguments")
	if id == nil || id.Kind() != "identifier" || args == nil || args.NamedChildCount() != 0 || q.macroShadow(u, id) {
		return ""
	}
	typ, constant := strings.CutPrefix(q.objectType(u, id, 0), "const ")
	if typ == "" || strings.ContainsAny(typ, "<*") || strings.HasPrefix(typ, "::") {
		return ""
	}
	c := q.visibleRecord(typ, id.StartByte())
	if c.node == nil || c.node.HasError() || c.node.Parent().Kind() == "template_declaration" || cppChildKind(c.node, "base_class_clause") {
		return ""
	}
	body := c.node.ChildByFieldName("body")
	if body == nil || cppChildKind(body, "preproc_if") || cppChildKind(body, "preproc_ifdef") {
		return ""
	}
	var result string
	counts := c.declarators(constant, cppPublic, true, func(_ *ts.Node, d, decl *ts.Node, kind int) {
		if kind != 2 || d.Kind() != "function_declarator" || decl.Parent().Kind() == "template_declaration" ||
			cppChildKind(d, "ref_qualifier") || cppChildKind(d, "requires_clause") || c.u.qualifier(d, "volatile") || c.u.storageClass(decl, "static") {
			return
		}
		if params := d.ChildByFieldName("parameters"); params != nil && params.ChildCount() == 2 {
			result = c.scalarType(decl)
		}
	})
	if counts["operator()"] != 1 {
		return ""
	}
	return result
}

// <cerrno> and <errno.h> guarantee int for the modifiable errno lvalue
// and these three integer constant expressions. No platform values or
// implementation-specific macros are assumed.
func standardErrorNumber(name string) bool {
	switch name {
	case "errno", "EDOM", "EILSEQ", "ERANGE":
		return true
	}
	return false
}

func (q *cppMemberLookup) errorNumber(u *cppUnit, n *ts.Node) bool {
	name := u.text(n)
	if !standardErrorNumber(name) {
		return false
	}
	if r, ok := u.refAt(u.span(n).Start); !ok || r.target.module != included || r.target.name != name {
		return false
	}
	if flags := q.flagsFor(protocol.FilePath(u.uri)); flags != nil {
		if _, overridden := flags.macros[name]; overridden || flags.uncertainDirs {
			return false
		}
	}
	found := false
	for _, h := range q.headers {
		if q.ctx != nil && q.ctx.Err() != nil {
			return false
		}
		if _, overridden := h.exports[name]; overridden || h.nativeDirectives == nil {
			return false
		}
		limit := len(h.imports)
		if h == u.file {
			limit = q.visible
		}
		for i, spec := range h.imports[:limit] {
			if spec != "<cerrno>" && spec != "<errno.h>" {
				continue
			}
			if q.modulePath(h, spec, q.knownModule) != "" {
				return false
			}
			if _, maybe := slices.BinarySearch(h.optional, i); !maybe && q.definiteHeader(u.file, h, q.visible, q.headers) {
				found = true
			}
		}
	}
	if !found {
		return false
	}
	// Even a standalone undef can invalidate the standard declaration.
	profile := cppFeatures{cppProjection: q.hints, ctx: q.ctx}
	if !profile.indexWriters() || len(profile.writers[name]) != 0 {
		return false
	}
	if bytes.Contains(u.src[:n.StartByte()], []byte("undef")) {
		writes := cppUndef.FindAllSubmatch(u.src[:n.StartByte()], 1025)
		if len(writes) > 1024 || slices.ContainsFunc(writes, func(m [][]byte) bool { return string(m[1]) == name }) {
			return false
		}
	}
	return true
}
