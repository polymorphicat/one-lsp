package jvm

import (
	"path/filepath"
	"slices"
	"strings"
)

// GroovySource includes Gradle's Groovy DSL. Kotlin scripts keep the .kts
// grammar and the independent Kotlin DSL bindings.
func GroovySource(name string) bool {
	switch filepath.Ext(name) {
	case ".groovy", ".gvy", ".gy", ".gsh", ".gradle":
		return true
	}
	return filepath.Base(name) == "Jenkinsfile"
}

func (b *builder) groovyFile(root *node) {
	for i, count := uint(0), root.NamedChildCount(); i < count; i++ {
		n := root.NamedChild(i)
		switch b.kind(n) {
		case "package_declaration":
			b.pkg, _ = b.kotlinPath(b.field(n, "name"))
		case "import_declaration":
			q := b.field(n, "name")
			path, last := b.kotlinPath(q)
			if last == nil || path == "" {
				continue
			}
			site := importSite{path: path, span: b.span(q), name: b.span(last), star: childToken(n, ".*") || childToken(n, "*")}
			if site.star {
				site.span.End = b.span(n).End
				b.stars = append(b.stars, path)
			} else {
				local := b.text(last)
				if alias := b.field(n, "alias"); alias != nil {
					local = b.text(alias)
					site.span.End = b.span(alias).End
				}
				// Two different explicit imports cannot establish a binding.
				if prev, ok := b.imports[local]; ok && prev != path {
					b.imports[local] = ""
				} else {
					b.imports[local] = path
				}
			}
			b.importSites = append(b.importSites, site)
		}
	}
	var predicates []groovyPredicateCall
	b.walkGroovy(root, nil, groovyScope{owner: b.pkg, block: root, pending: &predicates})
	b.bindGroovyPredicates(predicates)
}

// A script variable is local to its generated run() method. Closures can
// capture it, but the script's other methods and classes cannot.
type groovyScope struct {
	owner                       string
	block                       *node
	closure, static, implicitIt bool
	pending                     *[]groovyPredicateCall
	predicateReceiver           *node
}

func (b *builder) groovyDeclare(n, id *node, sc groovyScope, kind int) *symbol {
	var scope *node
	if kind == variable {
		scope = sc.block
		if scope == nil {
			return nil
		}
	}
	s := b.declare(n, id, sc.owner, kind, scope)
	if s == nil {
		return nil
	}
	if s.isType() || s.callable() {
		b.javaParameters(s, b.field(n, "type_parameters"))
	}
	s.private = childToken(n, "private") || kind == function
	s.static = childToken(n, "static")
	s.final = childToken(n, "final")
	if kind == field || kind == variable {
		s.mutable = !s.final
		s.setType(b.text(b.field(n, "type")))
		if kind == field {
			// A field with an explicit visibility modifier is not a Groovy property.
			s.jvmField = s.private || childToken(n, "protected") || childToken(n, "public")
		} else {
			s.scriptLocal = scope != nil && b.kind(scope) == "source_file"
		}
	}
	return s
}

func (b *builder) groovyMethod(n *node, sc groovyScope) {
	kind := method
	if sc.owner == b.pkg {
		kind = function
	}
	id := b.field(n, "name")
	if id == nil || b.kind(id) != "identifier" {
		return
	}
	s := b.groovyDeclare(n, id, sc, kind)
	if s == nil {
		return
	}
	s.setType(b.text(b.field(n, "return_type")))
	if !s.static && s.typ != "" && !slices.Contains(b.generics[s].params, s.typ) {
		s.resultParam = uint16(slices.Index(b.javaTypeParams, s.typ) + 1)
	}
	args := b.field(n, "parameters")
	if args == nil {
		return
	}
	for i, count := uint(0), args.NamedChildCount(); i < count; i++ {
		p := args.NamedChild(i)
		if b.kind(p) != "formal_parameter" {
			continue
		}
		typ := b.field(p, "type")
		s.params = append(s.params, b.declaredType(typ))
		if typ != nil && b.kind(typ) == "varargs_type" {
			s.maxArgs = -1
			return
		}
		if b.field(p, "default") == nil {
			s.minArgs++
		}
		s.maxArgs++
	}
}

func (b *builder) walkGroovy(n, parent *node, sc groovyScope) {
	var infer *symbol
	kind := b.kind(n)
	switch kind {
	case "package_declaration", "import_declaration", "line_comment", "block_comment", "groovydoc_comment", "string_fragment", "shebang":
		return
	case "class_declaration", "trait_declaration", "interface_declaration", "record_declaration", "annotation_type_declaration", "enum_declaration":
		sk := class
		if kind == "trait_declaration" || kind == "interface_declaration" {
			sk = iface
		}
		if s := b.groovyDeclare(n, b.field(n, "name"), sc, sk); s != nil {
			sc = groovyScope{owner: s.path(), pending: sc.pending}
			outer := b.javaTypeParams
			b.javaTypeParams = b.generics[s].params
			defer func() { b.javaTypeParams = outer }()
			for i, count := uint(0), n.NamedChildCount(); i < count; i++ {
				base := n.NamedChild(i)
				switch b.kind(base) {
				case "superclass", "super_interfaces", "extends_interfaces":
					b.bases(base, s)
				}
			}
		}
	case "method_declaration", "constructor_declaration":
		if kind == "method_declaration" {
			b.groovyMethod(n, sc)
		}
		sc.block, sc.static = n, childToken(n, "static")
	case "block", "catch_clause", "for_statement", "lambda_expression", "static_initializer":
		sc.block = n
		if kind == "static_initializer" {
			sc.static = true
		}
	case "closure":
		sc.predicateReceiver = nil
		if !sc.closure && sc.static && sc.owner != b.pkg && !b.partial && b.build == "" {
			sc.predicateReceiver = b.groovyPredicateReceiver(parent)
		}
		if sc.predicateReceiver != nil {
			first, checkpoint := len(b.refs), len(*sc.pending)
			defer func() {
				// Rebinding can occur after a call and affect a later iteration.
				for _, r := range b.refs[first:] {
					switch r.name {
					case "delegate", "resolveStrategy", "setDelegate", "setResolveStrategy", "rehydrate":
						*sc.pending = (*sc.pending)[:checkpoint]
						return
					}
				}
			}()
		}
		sc.block, sc.closure = n, true
		params := child(n, "closure_parameters")
		if params == nil {
			sc.implicitIt = true
		} else {
			for i := uint(0); i < params.NamedChildCount(); i++ {
				if b.text(b.field(params.NamedChild(i), "name")) == "it" {
					sc.implicitIt = false
				}
			}
		}
	case "for_in_statement":
		sc.block = n
		b.groovyDeclare(n, b.field(n, "variable"), sc, variable)
	case "formal_parameter", "closure_parameter", "catch_formal_parameter", "resource":
		b.groovyDeclare(n, b.field(n, "name"), sc, variable)
	case "enum_constant":
		if s := b.groovyDeclare(n, b.field(n, "name"), sc, field); s != nil {
			s.typ, s.static, s.jvmField = sc.owner, true, true
		}
	case "record_component":
		b.groovyDeclare(n, b.field(n, "name"), sc, field)
	case "variable_declarator", "local_variable_declaration":
		// Typed locals may inline multiple names. A def or field
		// declaration has a separate node for each declarator.
		decl := n
		if kind == "variable_declarator" {
			decl = parent
		}
		sk := variable
		if b.kind(decl) == "field_declaration" {
			sk = field
		}
		if kind == "local_variable_declaration" {
			for i, count := uint(0), n.NamedChildCount(); i < count; i++ {
				if n.FieldNameForNamedChild(uint32(i)) == "name" {
					b.groovyDeclare(decl, n.NamedChild(i), sc, sk)
				}
			}
		} else {
			infer = b.groovyDeclare(decl, b.field(n, "name"), sc, sk)
		}
	case "field_access":
		if b.build == "gradle" {
			b.gradleNode(n)
		}
	case "gstring_dollar_interpolation":
		b.groovyInterpolation(n, sc)
		return
	case "quoted_identifier":
		// A quoted method name may need a different spelling after a rename.
		// Retain the literal as an unresolved use, never as a navigation hit.
		if raw := b.text(n); len(raw) > 2 && (raw[0] == '\'' || raw[0] == '"') {
			b.refs = append(b.refs, &reference{name: raw[1 : len(raw)-1], span: b.span(n), owner: sc.owner, qualified: true, groovyKind: groovyDynamic})
		}
		return
	case "identifier", "type_identifier":
		b.groovyReference(n, parent, sc)
		return
	}
	for i, count := uint(0), n.NamedChildCount(); i < count; i++ {
		b.walkGroovy(n.NamedChild(i), n, sc)
	}
	switch kind {
	case "method_invocation", "object_creation_expression", "command_chain":
		b.groovyCall(n, sc)
	case "assignment_expression":
		// A dynamic local that is assigned again is not a reliable receiver.
		// Keep the declaration and all its uses, discard its inferred type.
		if id := b.field(n, "left"); id != nil && b.kind(id) == "identifier" {
			if s := b.local(b.text(id), b.span(id).Start); s != nil && s.typ == "" {
				s.init = nil
			}
		}
	}
	if infer != nil && infer.typ == "" && (infer.local || infer.final) {
		infer.init = b.expression(b.field(n, "value"))
	}
}

type groovyReferenceKind uint8

const (
	groovyValue groovyReferenceKind = iota
	groovyType
	groovyPointer
	groovyDirectField
	groovyDynamic
)

func (b *builder) groovyReference(n, parent *node, sc groovyScope) {
	if n.IsMissing() || n.StartByte() == n.EndByte() {
		return
	}
	r := &reference{name: b.text(n), owner: sc.owner, span: b.span(n), decl: b.declarations[n.StartByte()],
		groovyClosure: sc.closure, groovyStatic: sc.static}
	if b.kind(n) == "type_identifier" {
		r.groovyKind = groovyType
	}
	switch b.kind(parent) {
	case "map_entry", "named_argument":
		if key := b.field(parent, "key"); key != nil && key.Id() == n.Id() {
			return
		}
	case "qualified_type", "qualified_name":
		r.groovyKind = groovyType
		if prev := n.PrevNamedSibling(); prev != nil {
			r.qualified = true
			r.receiver = b.expression(prev)
		}
	case "field_access", "safe_navigation_expression", "safe_chain_dot_expression", "direct_field_access_expression", "safe_direct_field_access_expression", "safe_chain_direct_field_access_expression", "spread_dot_expression", "spread_direct_field_access_expression", "method_pointer_expression", "method_reference_expression":
		obj := b.field(parent, "object")
		if b.kind(parent) == "method_reference_expression" {
			obj = b.field(parent, "target")
		}
		if obj != nil && n.StartByte() >= obj.EndByte() {
			r.qualified = true
			r.receiver = b.expression(obj)
			switch b.kind(parent) {
			case "spread_dot_expression", "spread_direct_field_access_expression":
				// A spread refers to elements of an unknown runtime collection.
				r.groovyKind = groovyDynamic
				r.receiver = nil
			case "method_pointer_expression", "method_reference_expression":
				r.groovyKind = groovyPointer
			case "direct_field_access_expression", "safe_direct_field_access_expression", "safe_chain_direct_field_access_expression":
				r.groovyKind = groovyDirectField
			}
		}
	case "type_parameter", "labeled_statement":
		return
	}
	if sc.implicitIt && !r.qualified && r.name == "it" {
		r.groovyKind = groovyDynamic
	}
	b.identifiers[n.StartByte()] = r
	b.refs = append(b.refs, r)
}

// The grammar presents $user.name as one token, including the dollar sign.
// Preserve the sigil when renaming and expose separate receiver/property spans.
func (b *builder) groovyInterpolation(n *node, sc groovyScope) {
	raw := b.text(n)
	if len(raw) < 2 || raw[0] != '$' {
		return
	}
	off := int(n.StartByte()) + 1
	var prev *reference
	for name := range strings.SplitSeq(raw[1:], ".") {
		if name == "" {
			return
		}
		r := &reference{name: name, owner: sc.owner, span: b.scriptSpan(off, off+len(name)), receiver: prev, qualified: prev != nil, groovyClosure: sc.closure, groovyStatic: sc.static}
		b.refs = append(b.refs, r)
		if sc.implicitIt && prev == nil && name == "it" {
			r.groovyKind = groovyDynamic
		}
		prev = r
		off += len(name) + 1
	}
}

func (b *builder) groovyCall(n *node, sc groovyScope) {
	fn := b.field(n, "function")
	args := b.field(n, "arguments")
	start := uint(0)
	if b.kind(n) == "command_chain" {
		fn, args, start = b.field(n, "receiver"), n, 1
	}
	if b.build == "gradle" && args != nil && fn != nil {
		b.groovyGradleCall(n, fn, args, start)
	}
	r := b.expression(n)
	if r == nil {
		return
	}
	// Calling the result of another call must not overwrite its arguments.
	if r.arguments != nil {
		return
	}
	r.arguments = []argument{}
	if args != nil {
		for i, count := start, args.NamedChildCount(); i < count; i++ {
			a := args.NamedChild(i)
			if a.IsExtra() {
				continue
			}
			switch b.kind(a) {
			case "spread_arguments", "spread_map_entry", "named_argument":
				if b.kind(n) != "object_creation_expression" {
					// Map and spread arguments cannot be matched positionally.
					r.qualified, r.receiver, r.groovyKind = true, nil, groovyDynamic
					return
				}
			}
			r.arguments = append(r.arguments, b.callArgument(a))
		}
	}
	if b.field(n, "closure") != nil {
		r.arguments = append(r.arguments, argument{})
	} else if sc.predicateReceiver != nil && b.kind(n) == "method_invocation" && fn != nil && b.kind(fn) == "identifier" &&
		!r.qualified && r.groovyKind == groovyValue {
		*sc.pending = append(*sc.pending, groovyPredicateCall{r, sc.predicateReceiver})
	}
}

// Predicate calls are pending only during extraction. No syntax nodes are
// retained in the file index or cache.
type groovyPredicateCall struct {
	call     *reference
	receiver *node
}

func (b *builder) groovyPredicateReceiver(call *node) *node {
	if call == nil || b.kind(call) != "method_invocation" || b.field(call, "arguments") != nil {
		return nil
	}
	fn := b.field(call, "function")
	if fn == nil || b.kind(fn) != "field_access" {
		return nil
	}
	switch b.text(b.field(fn, "field")) {
	case "any", "every":
		return b.field(fn, "object")
	}
	return nil
}

// Standard any/every call their predicate without changing its delegate.
// Never assume that contract for an untyped receiver or a custom DSL.
func (b *builder) groovyPredicateSource(p groovyPredicateCall, members map[string]*symbol) bool {
	obj := p.receiver
	property := b.kind(obj) == "field_access"
	if property {
		obj = b.field(obj, "object")
		if obj == nil {
			return false
		}
	}
	switch b.kind(obj) {
	case "list_literal", "map_literal":
		return !property
	case "identifier":
		s := b.local(b.text(obj), b.span(obj).Start)
		if s == nil || s.typ == "" || b.javaTypeVariable(s.selection.Start, s.typ) {
			return false
		}
		typ := s.typ
		if path, ok := b.imports[typ]; ok {
			typ = path
		}
		// User declarations can shadow the implicit collection imports.
		if _, found := members[join(b.pkg, typ)]; found {
			return false
		}
		if _, found := members[join(p.call.owner, typ)]; found {
			return false
		}
		if property {
			// Recognize direct properties on Java reflection and Groovy
			// metadata objects. A Map key or script property can instead
			// hold an arbitrary object with its own any/every method.
			return typ == "java.lang.Class" || strings.HasPrefix(typ, "java.lang.reflect.") ||
				strings.HasPrefix(typ, "groovy.lang.Meta") || strings.HasPrefix(typ, "org.codehaus.groovy.ast.")
		}
		switch strings.TrimPrefix(typ, "java.util.") {
		case "List", "Set", "Map", "Collection", "Iterator", "Iterable", "java.lang.Iterable":
			return true
		}
		return strings.HasSuffix(typ, "[]")
	}
	return false
}

// Delay binding until all members, including later overloads, are known.
// Only reopen ordinary lookup for a unique static method of this exact class.
// Existing local shadowing, argument checking and visibility rules still apply.
func (b *builder) bindGroovyPredicates(calls []groovyPredicateCall) {
	if len(calls) == 0 || len(b.stars) != 0 {
		return
	}
	members := make(map[string]*symbol)
	for _, s := range b.symbols {
		if s.local {
			continue
		}
		name := s.path()
		if _, found := members[name]; found {
			members[name] = nil
		} else {
			members[name] = s
		}
	}
	for _, p := range calls {
		r := p.call
		if _, imported := b.imports[r.name]; imported {
			continue
		}
		s := members[join(r.owner, r.name)]
		if s != nil && s.kind == method && s.static && accepts(s, r.name, r.arity(), b.file) && b.groovyPredicateSource(p, members) {
			r.groovyClosure = false
		}
	}
}

func (f *file) insideScript(at Position) bool {
	for _, s := range f.symbols {
		if (s.isType() || s.callable()) && s.extent.Contains(at) {
			return false
		}
	}
	return true
}

// Parameter types can come from imports before their declarations are
// loaded. Two modules declaring the same type are still ambiguous when
// only one of the declarations has a member of the requested name.
func (idx *Index) groovyAmbiguousOwner(f *file, owner string) bool {
	pkg, typ := split(owner)
	if len(idx.members[pkg][typ]) < 2 {
		return false
	}
	found := false
	for _, s := range idx.sourceGroup(f, pkg, typ) {
		if s.isType() && visible(f, s) {
			if found {
				return true
			}
			found = true
		}
	}
	return false
}

// A receiver that failed expression analysis is not a package. Only recover
// a fully qualified type from a chain of ordinary, unshadowed identifiers.
func (idx *Index) groovyQualifiedType(f *file, r *reference) []*symbol {
	if r.receiver == nil || r.arity() >= 0 && r.groovyKind != groovyType {
		return nil
	}
	name := r.name
	for prev, depth := r.receiver, 0; prev != nil; prev, depth = prev.receiver, depth+1 {
		if depth > maxDepth || prev.arity() >= 0 || prev.qualified && prev.receiver == nil {
			return nil
		}
		if prev.receiver == nil && (f.local(prev.name, prev.span.Start) != nil || f.imports[prev.name] != "") {
			return nil
		}
		name = join(prev.name, name)
	}
	var out []*symbol
	for _, s := range idx.lookup(f, name, -1) {
		if s.isType() && visible(f, s) {
			out = append(out, s)
		}
	}
	return out
}

// Unknown arguments and dynamic coercions are insufficient evidence for
// choosing an overload. Resolve only the candidates the syntax supports.
// Type checking calls this with blank arguments to inspect the entire set.
func (idx *Index) groovyAccepts(f *file, r *reference, s *symbol) bool {
	if !visible(f, s) {
		return false
	}
	if r.name == "" {
		return true // explicit import
	}
	if s.isType() {
		return r.groovyKind == groovyType || r.groovyKind == groovyValue && r.arity() < 0
	}
	if s.private && s.kind != function && r.owner != s.owner {
		return false
	}
	if !r.qualified {
		if r.groovyClosure || s.kind == function && r.owner != f.pkg {
			return false
		}
		if !s.static && (r.groovyStatic || r.owner != s.owner && f.imports[r.name] == s.path()) {
			return false
		}
	}
	switch r.groovyKind {
	case groovyType, groovyDynamic:
		return false
	case groovyPointer:
		return s.callable() && s.name == r.name
	case groovyDirectField:
		return s.kind == field && s.name == r.name
	}
	// A property access is not an implicit call to a same-named method.
	if r.name == s.name && s.callable() != (r.arity() >= 0) {
		return false
	}
	if s.callable() && len(r.arguments) == len(s.params) && s.maxArgs >= 0 {
		for i, a := range r.arguments {
			if idx.groovyWrongArgument(s, i, a.literal) {
				return false
			}
		}
	}
	return true
}
