package lexical

import (
	"slices"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	ts "github.com/tree-sitter/go-tree-sitter"
)

// A Dart file retains relative names and declaration spans. Resolving a path
// (including a receiver's type) always uses the querying session's modules.
type dartFile struct {
	reexports   bool
	edges       []dartEdge
	decls       map[protocol.Range]dartDecl
	bases       map[protocol.Range]dartBases
	checks      []dartCheck
	projections map[protocol.Range]dartProjection
	rules       map[protocol.Range]dartRule
	arguments   map[protocol.Range][]dartEvidence
}

type dartEdge struct {
	spec, prefix    string
	export, limited bool
	show, hide      []string
}

func (e dartEdge) visible(name string) bool {
	return !strings.HasPrefix(name, "_") && (!e.limited || slices.Contains(e.show, name)) && !slices.Contains(e.hide, name)
}

// typ is a declared type, a superclass, or the path of an initializer.
// A call is marked with () to distinguish a class from its constructor.
type dartDecl struct {
	key, label string
	kind       int
	static     bool
	getter     bool
	// An initializer such as "var f = box.read" may hold a function
	// reference. Its target can change when another library is edited.
	inferredReference bool
	typ               binding
	params            []dartParam
}
type dartParam struct {
	name, label, typ string
	named, required  bool
	span             protocol.Range
}

const (
	dartName        = "\x00dart"
	dartNoDefault   = "\x00dartNoDefault"
	dartParameter   = "@"
	dartClassScope  = "\x00dartClass"
	dartNamespace   = 3
	dartClass       = 5
	dartMethod      = 6
	dartField       = 8
	dartConstructor = 9
	dartFunction    = 12
	dartVariable    = 13
	dartEnumMember  = 22
)

type dartScanner struct {
	*builder
	types         map[protocol.Range]*scope
	docs          map[uintptr]*scope
	callbacks     map[uintptr]string
	member        *scope
	class, result string
}

func (b *builder) scanDart(root *ts.Node) {
	b.dart = &dartFile{decls: make(map[protocol.Range]dartDecl)}
	d := dartScanner{builder: b, types: make(map[protocol.Range]*scope)}
	d.walk(root, b.top)
	for _, bases := range d.dart.bases {
		for i, b := range bases.others {
			bases.others[i] = dartBind(d.top, b.name)
		}
	}
	// A member can precede its field, an import can be shadowed by a
	// later top-level declaration, and return types can be recursive.
	for span, s := range d.types {
		decl := d.dart.decls[span]
		if decl.typ.name != "" {
			decl.typ = dartBind(s, decl.typ.name)
		}
		for i, input := range d.dart.arguments[span] {
			if input.path.name != "" {
				d.dart.arguments[span][i].path = dartBind(s, input.path.name)
			}
		}
		if pr, ok := d.dart.projections[span]; ok {
			if pr.shadowed(s) {
				delete(d.dart.projections, span)
			} else {
				if pr.elem.name != "" {
					pr.elem = dartBind(s, pr.elem.name)
				}
				for i, path := range pr.paths {
					pr.paths[i] = dartBind(s, path.name)
				}
				d.dart.projections[span] = pr
			}
		}
		d.dart.decls[span] = decl
	}
}

// Use the lexical root only. The rest depends on imports and receiver types
// and must be re-evaluated after another buffer changes.
func dartBind(s *scope, path string) binding {
	if plain, doc := strings.CutPrefix(path, dartDoc); doc {
		target := dartBind(s, plain)
		if target.module == dartName && strings.Contains(plain, ".") {
			target.name = dartDoc + target.name
		}
		return target
	}
	root, _, _ := strings.Cut(path, ".")
	root, _, _ = strings.Cut(root, dartParameter)
	root = strings.TrimSuffix(strings.TrimSuffix(root, "()"), "?")
	t := binding{module: dartName, name: path}
	if local, ok := s.lookup(root); ok {
		if path == root && root != "super" {
			return local
		}
		t.span = local.span
	} else if owner, ok := s.lookup(dartClassScope); ok {
		t.span = owner.span
		t.name = "?." + path
	}
	return t
}

func dartChild(n *ts.Node, kind string) *ts.Node {
	if n != nil {
		for i := uint(0); i < n.NamedChildCount(); i++ {
			if c := n.NamedChild(i); c.Kind() == kind {
				return c
			}
		}
	}
	return nil
}
func dartPrev(n *ts.Node) *ts.Node {
	for n = n.PrevNamedSibling(); n != nil && n.IsExtra(); n = n.PrevNamedSibling() {
	}
	return n
}
func dartNext(n *ts.Node) *ts.Node {
	for n = n.NextNamedSibling(); n != nil && n.IsExtra(); n = n.NextNamedSibling() {
	}
	return n
}

func (d *dartScanner) record(id *ts.Node, s *scope, decl dartDecl) {
	if id == nil || id.IsMissing() {
		return
	}
	name := d.text(id)
	if s == d.top || s == d.member {
		decl.key = name
		if s == d.member {
			decl.key = d.class + "." + name
		}
	}
	d.define(id, s, decl.kind, decl.key)
	d.annotate(id, s, decl)
}
func (d *dartScanner) annotate(id *ts.Node, s *scope, decl dartDecl) {
	span := d.span(id)
	if decl.label == "" {
		decl.label = d.text(id)
	}
	if decl.key == "" {
		decl.key = d.text(id)
	}
	d.dart.decls[span] = decl
	if decl.typ.name != "" {
		d.types[span] = s
		if pr, ok := d.projection(id, decl.typ.name); ok {
			d.setProjection(id, s, pr)
		}
	}
}

func (d *dartScanner) walk(n *ts.Node, s *scope) {
	if n != nil && n.Kind() == "documentation_comment" {
		d.documentation(n, s)
		return
	}
	if n == nil || n.IsMissing() || n.IsExtra() {
		return
	}
	switch n.Kind() {
	case "import_or_export":
		d.directive(n, s)
		return
	case "library_name", "part_of_directive", "part_directive", "annotation", "symbol_literal", "label", "combinator":
		return
	case "class_definition", "enum_declaration", "mixin_declaration", "extension_declaration", "extension_type_declaration":
		d.classDecl(n, s)
		return
	case "function_type":
		// Generic type parameters belong to this callback signature alone.
		d.children(n, &scope{parent: s}, nil)
		return
	case "typed_identifier":
		// Parameter names in Function(T name) describe the function type.
		// They cannot refer to a member or shadow another parameter's type.
		id := dartChild(n, "identifier")
		d.record(id, &scope{parent: s}, dartDecl{kind: dartVariable, label: d.text(n)})
		d.children(n, s, id)
		return
	case "formal_parameter_list":
		// A nested declaration such as void callback(String path) and
		// a legacy typedef each introduce an independent parameter list.
		d.parameters(n, &scope{parent: s})
		return
	case "type_alias", "type_parameter":
		id := dartChild(n, "type_identifier")
		d.record(id, s, dartDecl{kind: dartClass})
		if n.Kind() == "type_alias" && id != nil {
			d.callbackAlias(n, id, s)
			d.classAlias(n, id)
		}
		d.children(n, &scope{parent: s}, id)
		return
	case "enum_constant":
		id := n.ChildByFieldName("name")
		d.record(id, s, dartDecl{kind: dartEnumMember, static: true, typ: binding{name: d.class}})
		d.children(n, s, id)
		return
	case "declaration", "method_signature":
		if op := dartChild(n, "operator_signature"); op != nil {
			d.operator(n, op, s)
			return
		}
		if sig := dartFunctionNode(n); sig != nil {
			d.function(n, sig, s)
			return
		}
	case "function_signature", "getter_signature", "setter_signature":
		d.function(n, n, s)
		return
	case "function_body":
		// Scanned with the signature's parameter scope.
		return
	case "function_expression":
		nested := &scope{parent: s}
		params := d.parameters(n.ChildByFieldName("parameters"), nested)
		if path := d.callbacks[n.Id()]; path != "" && len(params) == 1 && params[0].typ == "" && !params[0].named && params[0].required {
			span := params[0].span
			decl := d.dart.decls[span]
			decl.typ.name = path
			d.dart.decls[span] = decl
			d.types[span] = s
		}
		prev := d.result
		d.result = ""
		d.walk(n.ChildByFieldName("body"), nested)
		d.result = prev
		return
	case "catch_clause":
		// The catch parameters and the block are siblings. Bind them
		// when entering their own block to avoid leaking into later arms.
		return
	case "block":
		s = &scope{parent: s}
		d.catchParameters(n, s)
	case "for_statement", "for_element":
		s = &scope{parent: s}
	case "initialized_variable_definition", "for_loop_parts":
		if n.Kind() == "for_loop_parts" && d.destructure(n, s) {
			return
		}
		if id := n.ChildByFieldName("name"); id != nil {
			d.variable(n, id, s, d.typePath(n, id), false)
			return
		}
	case "initialized_identifier_list", "static_final_declaration_list":
		typ := d.precedingType(n)
		static := n.Parent().Kind() == "declaration" && n.Parent().Child(0).Kind() == "static"
		for i := uint(0); i < n.NamedChildCount(); i++ {
			item := n.NamedChild(i)
			if id := dartChild(item, "identifier"); id != nil {
				d.variable(item, id, s, typ, static)
			}
		}
		return
	case "identifier", "type_identifier", "identifier_dollar_escaped", "this", "super":
		d.path(n, s)
		return
	case "return_statement":
		d.checkResult(n)
	case "assignment_expression":
		d.assignment(n)
	}
	d.children(n, s, nil)
}

func (d *dartScanner) children(n *ts.Node, s *scope, skip *ts.Node) {
	for i := uint(0); i < n.NamedChildCount(); i++ {
		child := n.NamedChild(i)
		if skip != nil && child.Id() == skip.Id() {
			continue
		}
		// A selector is an expression suffix, not a fresh lexical name.
		switch child.Kind() {
		case "selector", "conditional_assignable_selector", "unconditional_assignable_selector":
			if typeArgs := dartChild(child, "type_arguments"); typeArgs != nil {
				d.walk(typeArgs, s)
			}
			if typeArgs := dartChild(dartChild(child, "argument_part"), "type_arguments"); typeArgs != nil {
				d.walk(typeArgs, s)
			}
			if arg := dartArguments(child); arg != nil {
				d.walk(arg, s)
			}
			if index := dartIndex(child); index != nil {
				d.walk(index, s)
			}
		case "type_identifier", "identifier":
			if dartQualified(child) {
				continue
			}
			d.walk(child, s)
		default:
			d.walk(child, s)
		}
	}
}

func (d *dartScanner) classDecl(n *ts.Node, s *scope) {
	// A named mixin application declares a concrete class, unlike typedef.
	if application := dartChild(n, "mixin_application_class"); application != nil {
		n = application
	}
	id := n.ChildByFieldName("name")
	if id == nil {
		id = dartChild(n, "identifier")
	}
	if id == nil {
		// An unnamed extension is visible only inside its own library.
		// Its body and extended type still contain ordinary references.
		if n.Kind() == "extension_declaration" {
			nested := &scope{parent: s}
			d.docScope(n, nested)
			d.children(n, nested, nil)
		}
		return
	}
	parent := ""
	base := n.ChildByFieldName("superclass")
	if n.Kind() == "mixin_application_class" {
		base = dartChild(n, "mixin_application")
	}
	if base != nil {
		parent = d.typePath(base, nil)
	}
	switch n.Kind() {
	case "class_definition", "enum_declaration", "mixin_declaration":
		d.classBases(id, n, base)
	case "mixin_application_class":
		d.classBases(id, base, base)
	}
	d.record(id, s, dartDecl{kind: dartClass, typ: binding{name: parent}, label: "class " + d.text(id)})
	old, oldScope := d.class, d.member
	d.class, d.member = d.text(id), &scope{parent: s}
	self := binding{span: d.span(id)}
	d.docScope(n, d.member)
	d.member.put(dartClassScope, self)
	d.member.put("this", self)
	d.member.put("super", self)
	d.children(n, d.member, id)
	d.class, d.member = old, oldScope
}

func (d *dartScanner) variable(n, id *ts.Node, s *scope, typ string, static bool) {
	value := dartNext(id)
	kind := dartVariable
	if s == d.member {
		kind = dartField
	}
	label := typ + " " + d.text(id)
	reference := false
	if typ == "" {
		label = "var " + d.text(id)
		typ = d.infer(value)
		if typ != "" && n.Kind() != "for_loop_parts" {
			reference = typ != "this" && typ != "super" && !strings.HasSuffix(typ, "()")
			d.callEvidence(id, value, typ)
		}
		if typ != "" && n.Kind() == "for_loop_parts" {
			typ += ".*"
		}
	} else if value != nil && n.Kind() != "for_loop_parts" {
		d.checkScalar(value, typ, "assignment")
	}
	d.record(id, s, dartDecl{kind: kind, static: static, typ: binding{name: typ}, label: label, inferredReference: reference})
	// The loop binding is visible in the body only, not in its iterable.
	loop := n.Kind() == "for_loop_parts"
	if loop {
		s = s.parent
		if typ != "" {
			d.types[d.span(id)] = s
		}
	}
	if typ == "" {
		d.inferProjection(id, value, s, loop)
	}
	d.children(n, s, id)
}

func (d *dartScanner) precedingType(n *ts.Node) string {
	c := dartPrev(n)
	nullable := ""
	if c != nil && c.Kind() == "nullable_type" {
		nullable = "?"
		c = dartPrev(c)
	}
	if c != nil && c.Kind() == "type_arguments" {
		c = dartPrev(c)
	}
	if c == nil || c.Kind() != "type_identifier" {
		return ""
	}
	name := d.text(c)
	if dartQualified(c) {
		name = d.text(dartPrev(c)) + "." + name
	}
	return name + nullable
}
func (d *dartScanner) typePath(n, stop *ts.Node) string {
	var name string
	for i := uint(0); i < n.NamedChildCount(); i++ {
		part := n.NamedChild(i)
		if stop != nil && part.Id() == stop.Id() {
			break
		}
		switch part.Kind() {
		case "type_identifier":
			if name != "" {
				name += "."
			}
			name += d.text(part)
		case "nullable_type":
			name += "?"
		case "type_arguments", "mixins":
			return name
		}
	}
	return name
}

func (d *dartScanner) directive(n *ts.Node, s *scope) {
	spec := dartChild(dartChild(n, "library_import"), "import_specification")
	edge := dartEdge{export: spec == nil}
	if spec == nil {
		spec = dartChild(n, "library_export")
	}
	config := dartChild(spec, "configurable_uri")
	if config == nil || config.NamedChildCount() != 1 {
		return
	}
	literal := dartChild(dartChild(config, "uri"), "string_literal")
	raw := d.text(literal)
	if len(raw) < 3 || raw[0] != raw[len(raw)-1] || (raw[0] != '\'' && raw[0] != '"') || literal.NamedChildCount() > 0 {
		return
	}
	edge.spec = raw[1 : len(raw)-1]
	if strings.ContainsAny(edge.spec, "\x00\\") {
		return
	}
	d.module(literal, edge.spec)
	if id := dartChild(spec, "identifier"); id != nil {
		edge.prefix = d.text(id)
		d.record(id, s, dartDecl{kind: dartNamespace, label: "import " + raw + " as " + edge.prefix})
		delete(d.exports, edge.prefix)
	}
	for i := uint(0); i < spec.NamedChildCount(); i++ {
		filter := spec.NamedChild(i)
		if filter.Kind() != "combinator" {
			continue
		}
		var names []string
		for j := uint(0); j < filter.NamedChildCount(); j++ {
			id := filter.NamedChild(j)
			if id.Kind() != "identifier" {
				continue
			}
			names = append(names, d.text(id))
			d.reference(id, binding{module: edge.spec, name: d.text(id)})
		}
		if filter.Child(0).Kind() == "show" {
			if edge.limited {
				names = slices.DeleteFunc(names, func(s string) bool { return !slices.Contains(edge.show, s) })
			}
			edge.show, edge.limited = names, true
		} else {
			edge.hide = append(edge.hide, names...)
		}
	}
	d.dart.addEdge(edge)
}

// An import is not re-exported. Avoid walking an unrelated dependency's
// private imports and spending resolution steps on an empty export search.
func (f *dartFile) addEdge(edge dartEdge) {
	f.reexports = f.reexports || edge.export
	f.edges = append(f.edges, edge)
}

// Catch variables also shadow outer variables in untyped handlers. The
// optional second binding is a stack trace, never the exception type.
func (d *dartScanner) catchParameters(block *ts.Node, s *scope) {
	if p := block.Parent(); p == nil || p.Kind() != "try_statement" {
		return
	}
	prev := dartPrev(block)
	if prev == nil || prev.Kind() != "catch_clause" {
		return
	}
	args := dartChild(prev, "catch_parameters")
	if args == nil {
		return
	}
	typ := d.precedingType(prev)
	for i := uint(0); i < args.NamedChildCount(); i++ {
		id := args.NamedChild(i)
		if id.Kind() != "identifier" {
			continue
		}
		if d.text(id) != "_" {
			d.record(id, s, dartDecl{kind: dartVariable, typ: binding{name: typ}})
			if typ != "" {
				d.types[d.span(id)] = s.parent
			}
		}
		typ = ""
	}
}
