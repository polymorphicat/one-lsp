package lexical

import (
	"bytes"
	"context"
	"path/filepath"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	ts "github.com/tree-sitter/go-tree-sitter"
)

// Selecting a definition in an implementation file asks for its declaration
// in a header. Keep the implementation's own identity for callers and edits.
func (f *file) cppBody(path string, r ref) bool {
	if f.lang != "cpp" || r.target.module != "" || r.span != r.target.span || !cppImplementation(path) {
		return false
	}
	for _, sym := range f.outline {
		if sym.span == r.span {
			return sym.kind == 12 || sym.kind == 13
		}
	}
	return false
}

func cppImplementation(path string) bool {
	switch filepath.Ext(path) {
	case ".cc", ".cpp", ".cxx", ".C":
		return true
	}
	return false
}

// Compare the complete qualified declarator, including cv/ref qualifiers.
// Unsupported syntax, conditional declarations and competing matches all
// fail closed. Full signatures and source text stay request-local.
func (u *cppUnit) prototype(id *ts.Node, body bool) string {
	if id == nil || (id.Kind() != "identifier" && id.Kind() != "field_identifier") {
		return ""
	}
	name := nativeQualifiedName(id)
	d := name.Parent()
	if d == nil || d.Kind() != "function_declarator" || d.HasError() || d.Parent() == nil {
		return ""
	}
	decl := d.Parent()
	for decl.Kind() == "pointer_declarator" || decl.Kind() == "reference_declarator" {
		decl = decl.Parent()
		if decl == nil {
			return ""
		}
	}
	switch decl.Kind() {
	case "function_definition", "declaration", "field_declaration":
	default:
		return ""
	}
	if (decl.Kind() == "function_definition") != body || d.EndByte()-decl.StartByte() > 4096 {
		return ""
	}
	key := u.prototypeName(decl, name)
	if key == "" {
		return ""
	}
	return u.prototypeSignature(decl, d, key)
}

// For an override, the owning class is verified by declaration identity
// instead of a qualified name. This also admits anonymous namespaces.
func (u *cppUnit) prototypeSignature(decl, d *ts.Node, key string) string {
	if d.HasError() || d.EndByte()-decl.StartByte() > 4096 || cppChildKind(d, "trailing_return_type") || cppChildKind(d, "requires_clause") {
		return ""
	}
	result := u.prototypeResult(decl, d, key)
	if result == "" {
		return ""
	}
	parts := []string{key, result}
	args := d.ChildByFieldName("parameters")
	if args == nil || args.NamedChildCount() > 128 || cppChildKind(args, "...") {
		return ""
	}
	for i := uint(0); i < args.NamedChildCount(); i++ {
		p := args.NamedChild(i)
		if p.IsExtra() {
			continue
		}
		typ := u.prototypeParameter(p)
		if typ == "" {
			return ""
		}
		parts = append(parts, typ)
	}
	parts = append(parts, "")
	for i := uint(0); i < d.NamedChildCount(); i++ {
		c := d.NamedChild(i)
		if c.Kind() == "type_qualifier" || c.Kind() == "ref_qualifier" {
			parts = append(parts, u.text(c))
		}
	}
	return strings.Join(parts, "\x00")
}

// Before the qualified function name, an out-of-line definition looks up
// a return type outside the class. In its declaration a nested type takes
// precedence over a same-spelled namespace type.
func (u *cppUnit) prototypeResult(decl, d *ts.Node, key string) string {
	typ := u.text(decl.ChildByFieldName("type"))
	if typ == "" {
		parts := strings.Split(key, "::")
		if n := len(parts); n > 1 && parts[n-1] == parts[n-2] && len(parts[n-1]) > 0 {
			return "<constructor>"
		}
		return ""
	}
	if decl.Kind() == "function_definition" && macroIdentifier(typ) {
		typ = u.localResultAlias(decl, typ)
	}
	if body := decl.Parent(); body != nil && body.Kind() == "field_declaration_list" && macroIdentifier(typ) {
		for j := uint(0); j < body.NamedChildCount(); j++ {
			n := body.NamedChild(j)
			if n.Kind() == "field_declaration" {
				n = n.ChildByFieldName("type")
			}
			if n == nil {
				continue
			}
			switch n.Kind() {
			case "class_specifier", "struct_specifier", "enum_specifier", "alias_declaration":
				if u.text(n.ChildByFieldName("name")) == typ {
					typ = u.text(body.Parent().ChildByFieldName("name")) + "::" + typ
				}
			}
		}
	}
	for _, qual := range []string{"const", "volatile"} {
		if u.qualifier(decl, qual) {
			typ = qual + " " + typ
		}
	}
	if top := decl.ChildByFieldName("declarator"); top != nil && top.StartByte() < d.StartByte() {
		if top.EndByte() < d.EndByte() {
			return ""
		}
		typ += strings.Join(strings.Fields(string(u.src[top.StartByte():d.StartByte()])), " ")
	}
	return typ
}

// Match a simple local using-alias in the same declaration list. The
// target must itself be a qualified type, without pointer adjustments.
func (u *cppUnit) localResultAlias(decl *ts.Node, typ string) string {
	for p := decl.PrevNamedSibling(); p != nil; p = p.PrevNamedSibling() {
		if p.Kind() != "alias_declaration" || u.text(p.ChildByFieldName("name")) != typ {
			continue
		}
		desc := p.ChildByFieldName("type")
		if desc == nil || desc.HasError() || desc.NamedChildCount() != 1 || desc.NamedChild(0).Kind() != "qualified_identifier" {
			break
		}
		return u.text(desc)
	}
	return typ
}

// Keep declarator structure when removing the parameter name. An unnamed
// pointer and its named counterpart have the same type. Array dimensions,
// qualifiers and pointer depth must agree on both sides.
func (u *cppUnit) prototypeParameter(p *ts.Node) string {
	if p.Kind() != "parameter_declaration" && p.Kind() != "optional_parameter_declaration" {
		return ""
	}
	d := p.ChildByFieldName("declarator")
	if d == nil {
		return nativeParameterType(u.src, p)
	}
	start, end := d.StartByte(), d.EndByte()
	prefix := strings.Join(strings.Fields(string(u.src[p.StartByte():start])), " ")
	for d != nil {
		switch d.Kind() {
		case "pointer_declarator", "reference_declarator", "array_declarator":
			if d.Kind() == "reference_declarator" {
				d = d.NamedChild(0)
			} else {
				d = d.ChildByFieldName("declarator")
			}
		case "identifier":
			suffix := string(u.src[d.EndByte():end])
			before := string(u.src[start:d.StartByte()])
			return prefix + strings.Join(strings.Fields(before+suffix), " ")
		case "abstract_pointer_declarator", "abstract_reference_declarator", "abstract_array_declarator":
			return prefix + strings.Join(strings.Fields(string(u.src[start:end])), " ")
		default:
			return ""
		}
	}
	return ""
}

func (u *cppUnit) prototypeName(decl, name *ts.Node) string {
	key := u.text(name)
	member := false
	for p := decl.Parent(); p != nil; p = p.Parent() {
		switch p.Kind() {
		case "class_specifier", "struct_specifier", "namespace_definition":
			owner := p.ChildByFieldName("name")
			if owner == nil || owner.HasError() || owner.Kind() == "template_type" || len(key) > 512 {
				return ""
			}
			member = member || p.Kind() != "namespace_definition"
			key = u.text(owner) + "::" + key
		case "declaration_list", "field_declaration_list", "preproc_if", "preproc_ifdef", "preproc_else", "preproc_elif", "translation_unit":
		default:
			return ""
		}
	}
	if !member && u.storageClass(decl, "static") {
		return ""
	}
	return key
}

func (u *cppUnit) storageClass(decl *ts.Node, name string) bool {
	for i := uint(0); i < decl.NamedChildCount(); i++ {
		n := decl.NamedChild(i)
		if n.Kind() == "storage_class_specifier" && u.text(n) == name {
			return true
		}
	}
	return false
}

// A member can be declared in-class and defined inline later in the same
// header. Prefer the body only when the entire declarator matches.
func (q *cppCompletion) memberBody(u *cppUnit, id *ts.Node, decl protocol.Location) protocol.Location {
	name := u.src[id.StartByte():id.EndByte()]
	key := q.prototypeKey(u, id, false)
	if key == "" || !bytes.Contains(u.src, append([]byte("::"), name...)) {
		return decl
	}
	var loc protocol.Location
	if !q.matchingSignature(u, name, key, true, &loc) {
		return protocol.Location{}
	}
	if loc.URI != "" {
		return loc
	}
	return decl
}

func (v *cppView) definitionLocation(fn *cppFunction) protocol.Location {
	if fn.owner == "" {
		return fn.loc
	}
	f := v.files[protocol.FilePath(fn.loc.URI)]
	u := v.units[f]
	if u == nil || !bytes.Contains(u.src, []byte("::"+fn.name)) {
		return fn.loc
	}
	off, ok := protocol.Offset(string(u.src), fn.loc.Range.Start)
	if !ok || off >= len(u.src) {
		return protocol.Location{}
	}
	id := u.tree.RootNode().NamedDescendantForByteRange(uint(off), uint(off+1))
	if id == nil || u.text(id) != fn.name {
		return protocol.Location{}
	}
	q := cppCompletion{nativeLookup: v.nativeLookup, ctx: v.ctx, budget: 4096}
	return q.memberBody(u, id, fn.loc)
}

func (q *cppCompletion) prototypeKey(u *cppUnit, id *ts.Node, body bool) string {
	if id == nil || unknownNativeCondition(id, u.src, nil) {
		return ""
	}
	return q.possiblePrototypeKey(u, id, body)
}

// A declaration in an undecided branch can veto uniqueness but can
// never establish a binding. Check the full signature before rejecting
// a competing body so a different overload remains independent.
func (q *cppCompletion) possiblePrototypeKey(u *cppUnit, id *ts.Node, body bool) string {
	key := u.prototype(id, body)
	if key == "" {
		return ""
	}
	// Qualifying the result before the function name is common when a
	// method is defined outside the namespace owning the returned class.
	name, tail, _ := strings.Cut(key, "\x00")
	result, args, _ := strings.Cut(tail, "\x00")
	if macroIdentifier(result) {
		decl := nativeQualifiedName(id).Parent().Parent()
		if t := decl.ChildByFieldName("type"); t != nil && u.text(t) == result {
			if qualified := q.recordBinding(u, t); qualified != "" {
				key = name + "\x00" + qualified + "\x00" + args
			}
		}
	}
	return q.namespaceAt(u.file, uint32(id.StartPosition().Row)) + key
}

func (q *cppCompletion) recordBinding(u *cppUnit, t *ts.Node) string {
	if t == nil || t.Kind() != "type_identifier" {
		return ""
	}
	r, ok := u.refAt(u.span(t).Start)
	if !ok {
		return ""
	}
	target, span := u.file, r.target.span
	switch r.target.module {
	case "":
	case included:
		loc := q.nativeDefinitions(u.file, u.nativeUse(r))
		if len(loc) != 1 {
			return ""
		}
		target, span = q.files[protocol.FilePath(loc[0].URI)], loc[0].Range
	default:
		return ""
	}
	if target == nil {
		return ""
	}
	name := u.text(t)
	for _, sym := range target.outline {
		if sym.kind == 5 && sym.span == span && (sym.name == name || strings.HasSuffix(sym.name, "::"+name)) {
			return sym.name
		}
	}
	return ""
}

func (q *cppCompletion) headerMatches(u *cppUnit, word []byte, key string, match *protocol.Location) bool {
	root := q.parse(u)
	if root == nil {
		return false
	}
	defer u.tree.Close()
	return q.matchingSignature(u, word, key, false, match)
}

func (q *cppCompletion) matchingSignature(u *cppUnit, word []byte, key string, body bool, match *protocol.Location) bool {
	root := u.tree.RootNode()
	for start := 0; start < len(u.src); {
		i := bytes.Index(u.src[start:], word)
		if i < 0 {
			break
		}
		q.budget--
		if q.budget < 0 {
			return false
		}
		at := start + i
		start = at + len(word)
		id := root.NamedDescendantForByteRange(uint(at), uint(start))
		if id == nil || id.StartByte() != uint(at) || id.EndByte() != uint(start) {
			continue
		}
		got := q.possiblePrototypeKey(u, id, body)
		if got != key && (body || !q.qualifiedReturn(u, id, got, key)) {
			continue
		}
		if match.URI != "" || unknownNativeCondition(id, u.src, nil) {
			return false
		}
		*match = protocol.Location{URI: u.uri, Range: u.span(id)}
	}
	return true
}

func (idx *Index) cppPrototype(ctx context.Context, f *file, at protocol.Position, read func(string) []byte) protocol.Location {
	q := cppCompletion{nativeLookup: nativeLookup{Index: idx}, ctx: ctx, budget: 4096}
	u, off := idx.cppSiteUnit(f, at, read)
	if u == nil {
		return protocol.Location{}
	}
	visible := u.visibleImports(at)
	q.hints = q.projection(u, visible, read)
	root := q.parse(u)
	if root == nil {
		return protocol.Location{}
	}
	defer u.tree.Close()
	id := root.NamedDescendantForByteRange(uint(off), uint(off+1))
	return q.headerPrototype(u, id, visible)
}

// A namespace-scope static or anonymous-namespace function can identify
// its own definition. Its key must never pair implementations across
// translation units. Mirror the index's empty component for unnamed scopes.
func (u *cppUnit) localFunctionKey(id *ts.Node) string {
	if id == nil || id.Kind() != "identifier" {
		return ""
	}
	d := id.Parent()
	if d == nil || d.Kind() != "function_declarator" {
		return ""
	}
	decl := d.Parent()
	if decl == nil || decl.Kind() != "function_definition" || decl.HasError() || u.storageClass(decl, "extern") {
		return ""
	}
	if body := decl.ChildByFieldName("body"); body == nil || body.Kind() != "compound_statement" {
		return ""
	}
	local := u.storageClass(decl, "static")
	name := u.text(id)
	for p := decl.Parent(); p != nil; p = p.Parent() {
		switch p.Kind() {
		case "namespace_definition":
			owner := p.ChildByFieldName("name")
			if p.HasError() || len(name) > 512 {
				return ""
			}
			local = local || owner == nil
			name = u.text(owner) + "::" + name
		case "declaration_list", "translation_unit":
		default:
			return ""
		}
	}
	if !local {
		return ""
	}
	return u.prototypeSignature(decl, d, name)
}

func (q *cppCompletion) headerPrototype(u *cppUnit, id *ts.Node, visible int) protocol.Location {
	key := q.prototypeKey(u, id, true)
	local := false
	if key == "" {
		key = u.localFunctionKey(id)
		local = key != ""
	}
	if key == "" {
		if loc := q.instantiatedDeclaration(u, id, visible); loc.URI != "" {
			return loc
		}
		return q.externDeclaration(u, id, visible)
	}
	name := u.src[id.StartByte():id.EndByte()]
	if len(name) == 0 {
		return protocol.Location{}
	}
	var match protocol.Location
	headers := q.hints.files
	standalone := visible == len(u.imports)
	q.budget = 4096
	for _, h := range headers[1:] {
		if q.ctx != nil && q.ctx.Err() != nil {
			return protocol.Location{}
		}
		data := q.hints.source(h)
		if data == nil {
			return protocol.Location{}
		}
		if !bytes.Contains(data, name) {
			continue
		}
		if local {
			return protocol.Location{}
		}
		standalone = false
		if !q.headerMatches(&cppUnit{file: h, src: data}, name, key, &match) {
			return protocol.Location{}
		}
	}
	if match.URI != "" && q.definiteHeader(u.file, q.files[protocol.FilePath(match.URI)], visible, headers) {
		return match
	}
	if standalone && q.headersLoaded(q.ctx, headers, visible) {
		return q.standaloneFunction(u, id, key)
	}
	return protocol.Location{}
}

// A free function can define itself without any separate declaration. Only
// consider the original indexed token after a complete header search with
// no candidate spelling. A conflicting prototype must still fail closed.
func (q *cppCompletion) standaloneFunction(u *cppUnit, id *ts.Node, key string) protocol.Location {
	if id.Kind() != "identifier" || id.Parent().Kind() != "function_declarator" ||
		q.ctx != nil && q.ctx.Err() != nil {
		return protocol.Location{}
	}
	decl := id.Parent().Parent()
	if decl == nil || decl.Kind() != "function_definition" || decl.HasError() {
		return protocol.Location{}
	}
	path := protocol.FilePath(u.uri)
	f := q.files[path]
	span := u.span(id)
	name, _, _ := strings.Cut(key, "\x00")
	if f == nil || !cppImplementation(path) || f.exports[name] != (binding{span: span}) ||
		f.declaresMacro(u.text(id)) || f.macroBefore(u.text(id), span.Start.Line) {
		return protocol.Location{}
	}
	if flags := q.flagsFor(path); flags != nil {
		if m := flags.macros[u.text(id)]; m.defined || m.unknown {
			return protocol.Location{}
		}
	}
	return protocol.Location{URI: u.uri, Range: span}
}

// A recovering header may not have exported a class behind an inline
// namespace marker. Check the actual record in its definite include
// graph when the only discrepancy is a fully qualified return type.
func (q *cppCompletion) qualifiedReturn(u *cppUnit, id *ts.Node, got, want string) bool {
	if got == "" || q.hints == nil || !u.partial {
		return false
	}
	g, rest, _ := strings.Cut(got, "\x00")
	w, expected, _ := strings.Cut(want, "\x00")
	if g != w {
		return false
	}
	name, params, _ := strings.Cut(rest, "\x00")
	qualified, signature, _ := strings.Cut(expected, "\x00")
	if !macroIdentifier(name) || params != signature || !strings.HasSuffix(qualified, "::"+name) {
		return false
	}
	use := nativeUse{name: name, scope: u.enclosingNamespace(id), visible: u.visibleImports(u.span(id).Start)}
	lookup := cppMemberLookup{cppCompletion: cppCompletion{nativeLookup: q.nativeLookup, ctx: q.ctx, budget: 64, hints: q.hints}, headers: q.headersThrough(u.file, use.visible), visible: use.visible, loaded: map[*file]bool{}}
	lookup.units = []*cppUnit{{file: u.file, src: u.src}}
	defer lookup.close()
	if !lookup.collectRecords(name) {
		return false
	}
	for candidate := range use.names() {
		rec := lookup.record(candidate)
		if rec.node != nil {
			if candidate != qualified || rec.node.Kind() == "alias_declaration" || rec.u.file == u.file && rec.node.StartByte() >= id.StartByte() {
				return false
			}
			return q.definiteHeader(u.file, rec.u.file, use.visible, lookup.headers)
		}
		for _, h := range lookup.headers {
			if _, exists := h.exports[candidate]; exists {
				return false
			}
		}
	}
	return false
}
