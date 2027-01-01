package lexical

import (
	"bytes"
	"regexp"
	"slices"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	ts "github.com/tree-sitter/go-tree-sitter"
)

// Refine an otherwise unknown argument only after the call has bound to
// one prototype. These facts are local to the request. They cannot make
// an ambiguous overload unique or authorize a rename.
func (q *cppCompletion) bodyArgumentTypes(u, header *cppUnit, args *ts.Node, types []string, fn *cppFunction, read func(string) []byte, load CPPBodySearch) {
	if len(types) > 16 || !slices.Contains(types, "") || int(args.NamedChildCount()) != len(types) {
		return
	}
	if load != nil {
		needed := false
		for i, typ := range types {
			if typ == "" && u.needsArgumentHeaders(args.NamedChild(uint(i)), fn.types[i]) {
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
	var params *ts.Node
	if b := header.exports[fn.namespace+fn.name]; b.module == "" && b.span == fn.loc.Range {
		if id := q.identifierAt(header, fn.loc.Range.Start); id != nil && id.Parent() != nil {
			params = id.Parent().ChildByFieldName("parameters")
			if params != nil && int(params.NamedChildCount()) != len(types) {
				params = nil
			}
		}
	}
	for i, typ := range types {
		if q.ctx != nil && q.ctx.Err() != nil {
			return
		}
		n := args.NamedChild(uint(i))
		if params != nil && n.Kind() == "identifier" && fn.namespace != "" && typ == fn.namespace+fn.types[i] {
			// The indexed expression may already use its fully qualified
			// name while the declaration uses the local spelling.
			if t := lookup.boundParameter(header, params.NamedChild(uint(i))); t.named.URI != "" && t == lookup.boundArgument(u, n) {
				types[i] = fn.types[i]
			}
		}
		if typ != "" {
			continue
		}
		switch n.Kind() {
		case "field_expression":
			types[i] = lookup.scalarField(u, n)
		case "call_expression":
			types[i] = lookup.scalarCall(u, n)
		case "identifier", "pointer_expression":
			if n.Kind() == "identifier" && lookup.errorNumber(u, n) {
				types[i] = "int"
			} else if params != nil && n.Kind() == "identifier" && lookup.callbackValue(u, n, header, params.NamedChild(uint(i))) {
				types[i] = fn.types[i]
			} else if lookup.memberValue(u, n, fn, fn.types[i]) {
				types[i] = fn.types[i]
			}
		}
	}
}

func (u *cppUnit) needsArgumentHeaders(n *ts.Node, want string) bool {
	switch n.Kind() {
	case "identifier":
		return standardErrorNumber(u.text(n)) || strings.Contains(want, "<")
	case "pointer_expression":
		return u.text(n.ChildByFieldName("operator")) == "&" && strings.HasSuffix(want, "*")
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

// Argument-dependent lookup can find a free operator in a different
// header. Treat any potential unary overload as a reason to keep the
// prototype. Binary bitwise operators alone do not affect address-of.
var cppAddressOperator = regexp.MustCompile(`\boperator\s*(?:&|bitand)\s*\(\s*[^,)]*\)`)

// Resolve an unqualified data member only inside a verified method. A
// fresh address of such a member may add pointee constness for a unique
// prototype. Do not apply this rule to existing pointer variables.
func (q *cppMemberLookup) memberValue(u *cppUnit, n *ts.Node, fn *cppFunction, want string) bool {
	address := n.Kind() == "pointer_expression"
	if address {
		if u.text(n.ChildByFieldName("operator")) != "&" || !strings.HasSuffix(want, "*") {
			return false
		}
		want = strings.TrimSuffix(want, "*")
		n = n.ChildByFieldName("argument")
	}
	if n == nil || n.Kind() != "identifier" || !strings.Contains(want, "<") || q.macroShadow(u, n) {
		return false
	}
	if r, ok := u.refAt(u.span(n).Start); !ok || r.target.module != included {
		return false
	}
	env := q.enclosingMethod()
	if env.name == "" || env.static || env.invalid {
		return false
	}
	m := q.resolveAccess(env.name, cppAccess{name: u.text(n), constant: env.constant}, n.StartByte())
	if m.kind != 5 || m.d.Kind() != "field_identifier" || m.decl.HasError() || m.owner.u.qualifier(m.decl, "volatile") {
		return false
	}
	typ := m.decl.ChildByFieldName("type")
	elem, constant := strings.CutPrefix(want, "const ")
	if m.owner.u.text(typ) != elem {
		return false
	}
	base, param := cppOneType(m.owner.u, typ)
	if param == nil || !strings.Contains(base, "::") || param.NamedChildCount() != 1 || param.NamedChild(0).Kind() != "primitive_type" {
		return false
	}
	rec := q.visibleRecord(elem, n.StartByte())
	if rec.node == nil || rec.node.Kind() == "alias_declaration" || !q.baseVisible(m.owner, rec) {
		return false
	}
	header := q.files[protocol.FilePath(fn.loc.URI)]
	if header == nil || !slices.Contains(q.walkHeaders(header, header.visibleImports(fn.loc.Range.Start), true), rec.u.file) {
		return false
	}
	if address {
		if binding := header.exports[fn.namespace+fn.name]; binding.module != "" || binding.span != fn.loc.Range {
			return false
		}
		if !constant && (env.constant || m.owner.u.qualifier(m.decl, "const")) {
			return false
		}
		if cppChildKind(rec.node, "base_class_clause") {
			return false
		}
		for _, h := range q.headers {
			data := q.hints.source(h)
			if data == nil || bytes.Contains(data, []byte("operator")) && cppAddressOperator.Match(data) {
				return false
			}
		}
	}
	return true
}
