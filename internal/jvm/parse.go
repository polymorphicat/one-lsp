package jvm

import (
	"bytes"
	"fmt"
	"github.com/polymorphicat/one-lsp/internal/syntax"
	"net/url"
	"path"
	"slices"
	"sort"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	"github.com/polymorphicat/one-lsp/internal/rpc"

	groovy "github.com/dekobon/tree-sitter-groovy/bindings/go"
	kotlin "github.com/tree-sitter-grammars/tree-sitter-kotlin/bindings/go"
	ts "github.com/tree-sitter/go-tree-sitter"
	java "github.com/tree-sitter/tree-sitter-java/bindings/go"
	scala "github.com/tree-sitter/tree-sitter-scala/bindings/go"
)

type node = ts.Node

// Only the extraction pass holds native tree nodes and the source buffer.
type builder struct {
	*grammarInfo
	injections []injectedField
	components map[string]*springInfo
	*file
	src            []byte
	lines          []int
	excess         []int // byte offsets that do not add a UTF-16 code unit
	declarations   map[uint]*symbol
	identifiers    map[uint]*reference
	implicit       string
	javaTypeParams []string
}

func newSourceFile(uri string) (*file, error) {
	u, err := url.Parse(uri)
	if err != nil {
		return nil, err
	}
	ext := path.Ext(u.Path)
	f := &file{
		uri: uri, build: BuildLanguage(u.Path), gradle: protocol.GradleScript(uri),
		kotlin: ext == ".kt" || ext == ".kts", scala: ext == ".scala" || ext == ".sbt",
		groovy: GroovySource(u.Path), imports: make(map[string]string),
	}
	for _, part := range strings.Split(u.Path, "/") {
		if strings.HasSuffix(part, "Main") || strings.HasSuffix(part, "Test") {
			f.sourceSet = strings.TrimSuffix(strings.TrimSuffix(part, "Main"), "Test")
		}
	}
	if f.kotlin {
		f.facade = firstCase(strings.TrimSuffix(path.Base(u.Path), ext), true) + "Kt"
	}
	return f, nil
}

func Grammar(uri string) *ts.Language {
	if GroovySource(uri) {
		return ts.NewLanguage(groovy.Language())
	}
	switch path.Ext(uri) {
	case ".java":
		return ts.NewLanguage(java.Language())
	case ".kt", ".kts":
		return ts.NewLanguage(kotlin.Language())
	case ".scala", ".sbt":
		return ts.NewLanguage(scala.Language())
	}
	return nil
}

func parse(uri string, src []byte) (*file, error) {
	return parseSource(uri, src, false)
}

func parseSource(uri string, src []byte, completion bool) (*file, error) {
	f, err := newSourceFile(uri)
	if err != nil {
		return nil, err
	}
	f.kotlinCompletion = f.kotlin && completion
	b := sourceBuilder(f, src)
	b.declarations = map[uint]*symbol{}
	b.identifiers = map[uint]*reference{}
	if f.build == "maven" {
		b.pom()
		return f, nil
	}
	p := ts.NewParser()
	defer p.Close()
	lang := Grammar(uri)
	if lang == nil {
		return nil, fmt.Errorf("unsupported JVM source %q", uri)
	}
	if err := p.SetLanguage(lang); err != nil {
		return nil, err
	}
	tree := syntax.Parse(p, src)
	if tree == nil {
		return nil, fmt.Errorf("could not parse %s", uri)
	}
	// The Kotlin grammar can consume the next class as an error when two
	// single-line class bodies omit the final semicolon. Retry only on a
	// syntax error, keeping every original byte offset and source spelling.
	if f.kotlin && tree.RootNode().HasError() && bytes.Contains(src, []byte(" }")) {
		retry := syntax.Parse(p, bytes.ReplaceAll(src, []byte(" }"), []byte(";}")))
		if retry != nil {
			if !retry.RootNode().HasError() {
				tree.Close()
				tree = retry
			} else {
				retry.Close()
			}
		}
	}
	defer tree.Close()
	root := tree.RootNode()
	f.partial = root.HasError()
	if f.partial {
		f.problems = syntax.Collect(root, b.span)
	}
	if f.groovy {
		b.groovyFile(root)
		return f, nil
	}
	if f.scala {
		b.scalaFile(root)
		return f, nil
	}
	for i, count := uint(0), root.NamedChildCount(); i < count; i++ {
		n := root.NamedChild(i)
		switch b.kind(n) {
		case "package_header":
			f.pkg, _ = b.kotlinPath(child(n, "qualified_identifier"))
		case "package_declaration":
			f.pkg = b.text(child(n, "identifier", "scoped_identifier"))
		case "file_annotation":
			if strings.Contains(b.text(n), "JvmName(") {
				args := child(child(n, "constructor_invocation"), "value_arguments")
				if name := child(child(args, "value_argument"), "string_literal"); name != nil {
					f.facade = strings.Trim(b.text(name), "\"")
				}
			}
		case "import":
			b.kotlinImport(n)
		case "import_declaration":
			qualified := child(n, "identifier", "scoped_identifier")
			if qualified == nil {
				continue
			}
			name := b.text(qualified)
			if star := child(n, "asterisk"); star != nil {
				f.stars = append(f.stars, name)
				span := b.span(qualified)
				span.End = b.span(star).End
				f.importSites = append(f.importSites, importSite{path: name, span: span, name: b.span(star), star: true})
				continue
			}
			_, local := split(name)
			f.imports[local] = name
			last := b.field(qualified, "name")
			if last == nil {
				last = qualified
			}
			f.importSites = append(f.importSites, importSite{path: name, span: b.span(qualified), name: b.span(last)})
		}
	}
	b.walk(root, nil, "", f.pkg, nil)
	b.linkInjections()
	return f, nil
}

func child(n *node, kinds ...string) *node {
	if n == nil {
		return nil
	}
	for i, count := uint(0), n.NamedChildCount(); i < count; i++ {
		c := n.NamedChild(i)
		kind := c.Kind()
		for _, k := range kinds {
			if kind == k {
				return c
			}
		}
	}
	return nil
}

func (b *builder) text(n *node) string {
	if n == nil {
		return ""
	}
	return n.Utf8Text(b.src)
}

func (b *builder) position(p ts.Point) Position {
	start := b.lines[p.Row]
	extra := sort.SearchInts(b.excess, start+int(p.Column)) - sort.SearchInts(b.excess, start)
	return Position{Line: uint32(p.Row), Character: uint32(int(p.Column) - extra)}
}

func (b *builder) span(n *node) Range {
	return Range{Start: b.position(n.StartPosition()), End: b.position(n.EndPosition())}
}

func (b *builder) declare(n, id *node, owner string, kind int, scope *node) *symbol {
	if id == nil || id.IsMissing() {
		return nil
	}
	end := n.EndByte()
	if b.scala {
		if body := b.field(n, "body"); body != nil {
			end = body.StartByte()
		}
	} else if body := child(n, "class_body", "interface_body", "block", "function_body", "enum_body"); body != nil {
		end = body.StartByte()
	}
	sig := b.src[n.StartByte():end]
	if len(sig) > 512 {
		sig = sig[:512]
	}
	s := &symbol{file: b.file, owner: owner, name: strings.Trim(b.text(id), "`"), kind: kind,
		selection: b.span(id), extent: b.span(n), signature: strings.Join(strings.Fields(string(sig)), " ")}
	if b.kotlin && (s.isType() || s.callable()) {
		b.kotlinTypeParameters(s, child(n, "type_parameters"))
	}
	mods := child(n, "modifiers")
	if mods != nil && !b.kotlin && !b.scala {
		if kind == method || kind == field {
			s.static = childToken(mods, "static")
		} else if kind == class {
			s.final = childToken(mods, "final")
		}
	}
	if !b.kotlin && !b.scala && (kind == field || kind == variable) {
		s.mutable = b.kind(n) != "constant_declaration" && (mods == nil || !childToken(mods, "final"))
	}
	if kind == field && b.kind(n) == "constant_declaration" {
		s.static = true // Java interface constant
	}
	if b.kind(n) == "parameter" {
		if prev := n.PrevNamedSibling(); prev != nil && b.kind(prev) == "parameter_modifiers" {
			mods = prev
		}
	}
	if !b.scala && !b.groovy {
		b.springDeclaration(s, n, mods)
		b.springParameter(s, n, scope)
	}
	if s.spring != nil && len(s.spring.beans) > 0 {
		b.beans = append(b.beans, s)
	}
	for _, mod := range strings.Fields(b.text(mods)) {
		switch mod {
		case "private":
			s.private = true
		case "@JvmField", "const":
			s.jvmField = true
		}
	}
	if scope != nil {
		s.local = true
		s.scope = b.span(scope)
	}
	b.declarations[id.StartByte()] = s
	b.symbols = append(b.symbols, s)
	return s
}

func typeName(t string) string {
	name, _, _ := strings.Cut(t, "<")
	return strings.TrimRight(strings.TrimSpace(name), "?")
}

func (s *symbol) setType(raw string) {
	s.typ = typeName(raw)
	_, s.typeArgs, _ = strings.Cut(raw, "<")
}

// Return the requested top-level type argument without splitting inner
// generic lists or Kotlin function parameter tuples on their commas.
func (s *symbol) typeArgument(index int) string {
	raw, depth, start := s.typeArgs, 0, 0
	for i, ch := range raw {
		switch ch {
		case '<', '(':
			depth++
		case ')':
			depth--
		case '>':
			if i > 0 && raw[i-1] == '-' {
				continue
			}
			if depth > 0 {
				depth--
				continue
			}
			fallthrough
		case ',':
			if depth != 0 {
				continue
			}
			if index == 0 {
				t := strings.TrimSpace(raw[start:i])
				t = strings.TrimPrefix(strings.TrimPrefix(t, "out "), "? extends ")
				return typeName(t)
			}
			if ch == '>' {
				return ""
			}
			start = i + 1
			index--
		}
	}
	return ""
}

func (s *symbol) elementType() string {
	_, name := split(s.typ)
	switch name {
	case "Array", "List", "MutableList", "Set", "MutableSet", "Collection", "Iterable", "Sequence":
		return s.typeArgument(0)
	}
	return ""
}

// The Kotlin grammar sometimes parses an annotated typealias on one
// line as an infix expression, e.g. the stdlib StringBuilder alias.
func (b *builder) annotatedAlias(n *node) {
	left := b.field(n, "left")
	if left == nil || b.kind(left) != "annotated_expression" {
		return
	}
	for left != nil && b.kind(left) == "annotated_expression" {
		left = child(left, "annotated_expression", "infix_expression")
	}
	op := child(left, "identifier")
	if b.text(op) != "typealias" {
		return
	}
	name := op.NextNamedSibling()
	if name != nil && b.kind(name) == "identifier" {
		if s := b.declare(n, name, b.pkg, class, nil); s != nil {
			s.private = strings.Contains(b.text(left), "private ")
		}
	}
}

func (b *builder) bases(n *node, s *symbol) {
	switch b.kind(n) {
	case "user_type", "type_identifier", "qualified_type", "scoped_type_identifier", "generic_type":
		s.bases = append(s.bases, typeName(b.text(n)))
		if !b.kotlin && b.kind(n) == "generic_type" {
			b.baseArguments(s, child(n, "type_arguments"))
		}
	case "superclass", "super_interfaces", "extends_interfaces", "type_list", "delegation_specifiers", "delegation_specifier", "constructor_invocation":
		for i, count := uint(0), n.NamedChildCount(); i < count; i++ {
			b.bases(n.NamedChild(i), s)
		}
	}
}

// Keep outer nullability on parameters and extension receivers. A '?' on
// a type argument (List<User?>) does not make the receiver nullable.
func (b *builder) declaredType(n *node) string {
	name := typeName(b.text(n))
	if b.kotlin && n != nil && b.kind(n) == "nullable_type" {
		return name + "?"
	}
	return name
}

// Java allows array brackets after a declarator, including a method's
// parameter list. A declaration can mix scalar and array variables.
func (b *builder) javaDimensions(declarator *node) string {
	if b.kotlin || b.scala {
		return ""
	}
	dims := b.field(declarator, "dimensions")
	if dims == nil {
		return ""
	}
	count := 0
	for i := uint(0); i < dims.ChildCount(); i++ {
		if b.kind(dims.Child(i)) == "[" {
			count++
		}
	}
	return strings.Repeat("[]", count)
}

// functionInfo records the callable arity and explicit return type. An
// expression body can supply an inferred result after its children are indexed.
func (b *builder) functionInfo(n *node, s *symbol) *node {
	params := child(n, "function_value_parameters", "formal_parameters")
	if params != nil {
		for i := uint(0); i < params.NamedChildCount(); i++ {
			param := params.NamedChild(i)
			switch b.kind(param) {
			case "parameter", "formal_parameter", "spread_parameter":
				s.maxArgs++
				typ := b.field(param, "type")
				if b.kotlin {
					typ = child(param, "user_type", "nullable_type")
					next := param.NextSibling()
					for next != nil && next.IsExtra() {
						next = next.NextSibling()
					}
					s.formals = append(s.formals, namedFormal{
						name:     strings.Trim(b.text(child(param, "identifier")), "`"),
						optional: next != nil && b.kind(next) == "=",
					})
				}
				s.params = append(s.params, b.declaredType(typ)+b.javaDimensions(param))
			}
		}
		s.minArgs = s.maxArgs
		for i := uint(0); i < params.ChildCount(); i++ {
			if params.Child(i).Kind() == "=" && s.minArgs > 0 {
				s.minArgs--
			}
		}
		if child(params, "spread_parameter") != nil || strings.Contains(b.text(params), "vararg ") {
			if s.minArgs > 0 {
				s.minArgs--
			}
			s.maxArgs = -1
		}
	}
	if b.kotlin {
		for i, count := uint(0), n.NamedChildCount(); i < count; i++ {
			c := n.NamedChild(i)
			if b.kind(c) == "user_type" || b.kind(c) == "nullable_type" {
				if c.EndByte() <= b.field(n, "name").StartByte() {
					s.extension = b.declaredType(c)
				} else if params != nil && c.StartByte() >= params.EndByte() {
					s.setType(b.text(c))
				}
			}
		}
		if body := child(n, "function_body"); body != nil && s.typ == "" {
			return body.NamedChild(0)
		}
	} else {
		s.setType(b.text(b.field(n, "type")))
		s.typ += b.javaDimensions(n)
	}
	if s.typ == "" || s.typeArgs != "" {
		return nil
	}
	// A method's own type variables shadow those declared by the class.
	if b.typeParameter(child(n, "type_parameters"), s.typ) == 0 {
		if s.javaMethod() && !s.static {
			s.resultParam = uint16(slices.Index(b.javaTypeParams, s.typ) + 1)
		}
		return nil
	}
	// Record T -> T only if just one parameter supplies the return type.
	if s.maxArgs > 0 && s.maxArgs <= 128 {
		for j, param := range s.params {
			if param == s.typ {
				if s.resultInput != 0 {
					s.resultInput = 0
					break
				}
				s.resultInput = uint16(j + 1)
			}
		}
	}
	return nil
}

// Type argument positions are one-based. Comments do not consume a slot.
func (b *builder) typeParameter(params *node, typ string) uint16 {
	if params == nil {
		return 0
	}
	var slot uint16
	for i, n := uint(0), params.NamedChildCount(); i < n && slot < 128; i++ {
		formal := params.NamedChild(i)
		if b.kind(formal) == "type_parameter" {
			slot++
			if b.text(child(formal, "identifier", "type_identifier")) == typ {
				return slot
			}
		}
	}
	return 0
}

func (b *builder) walk(n, parent *node, parentKind, owner string, scope *node) {
	if b.gradle {
		b.gradleNode(n)
	}
	var inferred *symbol
	var value *node
	nodeKind := b.kind(n)
	switch nodeKind {
	case "line_comment", "comment":
		if bytes.Contains(b.src[n.StartByte():n.EndByte()], []byte("one-lsp:")) {
			if note, ok := rpc.Comment(b.span(n), b.text(n), b.src[n.EndByte():]); ok {
				b.notes = append(b.notes, note)
			}
		}
		return
	case "package_header", "package_declaration", "file_annotation", "import", "import_declaration":
		return
	case "type_alias":
		b.declare(n, b.field(n, "type"), owner, class, scope)
	case "assignment":
		if b.kotlin && parentKind == "source_file" {
			b.annotatedAlias(n)
		}
	case "class_declaration", "interface_declaration", "object_declaration", "enum_declaration", "record_declaration", "annotation_type_declaration":
		kind := class
		if nodeKind == "interface_declaration" || childToken(n, "interface") {
			kind = iface
		}
		if s := b.declare(n, b.field(n, "name"), owner, kind, scope); s != nil {
			owner = s.path()
			scope = nil
			for i, count := uint(0), n.NamedChildCount(); i < count; i++ {
				b.bases(n.NamedChild(i), s)
			}
			b.springRepository(s)
			if !b.kotlin && !b.scala {
				outer := b.javaTypeParams
				b.javaTypeParams = b.javaParameters(s, child(n, "type_parameters"))
				defer func() { b.javaTypeParams = outer }()
			}
		}
	case "function_declaration", "method_declaration":
		kind := method
		if owner == b.pkg {
			kind = function
		}
		if s := b.declare(n, b.field(n, "name"), owner, kind, scope); s != nil {
			if !b.kotlin {
				b.javaParameters(s, child(n, "type_parameters"))
			}
			inferred = s
			value = b.functionInfo(n, s)
			if s.extension != "" {
				old := b.implicit
				b.implicit = typeName(s.extension)
				defer func() { b.implicit = old }()
			}
		}
		scope = n
	case "enhanced_for_statement":
		scope = n
		if v := b.declare(n, b.field(n, "name"), owner, variable, scope); v != nil {
			v.setType(b.text(b.field(n, "type")))
		}
	case "for_statement":
		scope = n
		if b.kotlin {
			if v := child(n, "variable_declaration"); v != nil {
				inferred = b.declare(v, child(v, "identifier"), owner, variable, n)
				if inferred != nil {
					inferred.loop = true
					value = v.NextNamedSibling()
				}
			}
		}
	case "constructor_declaration", "block", "lambda_literal", "lambda_expression":
		if b.kotlinCompletion && nodeKind == "lambda_literal" {
			b.kotlinLambdaParameter(n, owner)
		}
		if b.gradle && nodeKind == "lambda_literal" {
			outer := b.implicit
			if receiver := b.gradleReceiver(n); receiver != "" || outer == gradleTasks || gradleTaskType(outer) {
				b.implicit = receiver
				defer func() { b.implicit = outer }()
			}
		}
		scope = n
	case "class_parameter", "parameter", "property_declaration":
		v := n
		if nodeKind == "property_declaration" {
			v = child(n, "variable_declaration")
		}
		kind := field
		if scope != nil {
			kind = variable
		}
		if s := b.declare(n, child(v, "identifier"), owner, kind, scope); s != nil {
			if nodeKind == "property_declaration" {
				s.extension = b.declaredType(child(n, "user_type", "nullable_type"))
			}
			s.setType(b.text(child(v, "user_type", "nullable_type")))
			s.mutable = childToken(n, "var")
			if s.typ == "" && nodeKind == "property_declaration" && n.NamedChildCount() > 1 {
				inferred = s
				value = n.NamedChild(n.NamedChildCount() - 1)
			}
		}
	case "formal_parameter", "variable_declarator":
		decl := n
		if nodeKind == "variable_declarator" {
			decl = parent
		}
		kind := field
		if scope != nil {
			kind = variable
		}
		if s := b.declare(decl, b.field(n, "name"), owner, kind, scope); s != nil {
			s.setType(b.text(b.field(decl, "type")))
			s.typ += b.javaDimensions(n)
			if s.typ == "var" {
				s.typ = ""
				inferred = s
				value = b.field(n, "value")
			}
		}
	case "identifier", "type_identifier", "this", "this_expression", "super", "super_expression":
		b.addReference(n, parent, parentKind, owner)
		return
	}
	for i, count := uint(0), n.NamedChildCount(); i < count; i++ {
		b.walk(n.NamedChild(i), n, nodeKind, owner, scope)
	}
	if nodeKind == "assignment_expression" && len(b.components) > 0 {
		b.recordAssignment(n, owner)
	}
	if nodeKind == "call_expression" || nodeKind == "method_invocation" || nodeKind == "object_creation_expression" {
		b.call(n)
	}
	if inferred != nil {
		inferred.init = b.expression(value)
	}
}

func childToken(n *node, kind string) bool {
	for i, count := uint(0), n.ChildCount(); i < count; i++ {
		if n.Child(i).Kind() == kind {
			return true
		}
	}
	return false
}

// expression points to the identifier producing an expression's value, not
// to the last token inside its argument list.
func (b *builder) expression(n *node) *reference {
	for n != nil {
		switch b.kind(n) {
		case "string", "string_literal", "multiline_string_literal":
			return &reference{name: "<string>"}
		case "index_expression":
			if b.kotlinCompletion && n.NamedChildCount() == 2 {
				return &reference{name: "<index>", receiver: b.expression(n.NamedChild(0)), qualified: true}
			}
			return nil
		case "method_invocation":
			if b.groovy {
				n = b.field(n, "function")
			} else {
				n = b.field(n, "name")
			}
		case "safe_navigation_expression", "safe_chain_dot_expression":
			n = b.field(n, "property")
		case "command_chain":
			n = b.field(n, "receiver")
		case "direct_field_access_expression", "safe_direct_field_access_expression":
			n = b.field(n, "field")
		case "field_expression", "field_access":
			n = b.field(n, "field")
		case "binary_expression":
			right := b.field(n, "right")
			if right == nil || b.kind(right) != "throw_expression" || !childToken(n, "?:") {
				return nil
			}
			n = b.field(n, "left")
		case "object_creation_expression":
			n = b.field(n, "type")
		case "qualified_type", "stable_identifier", "stable_type_identifier", "navigation_expression", "scoped_type_identifier", "scoped_identifier", "user_type":
			if n.NamedChildCount() == 0 {
				return nil
			}
			n = n.NamedChild(n.NamedChildCount() - 1)
		case "unary_expression":
			// tree-sitter-kotlin groups !x.test() as (!x).test(). A bare
			// prefix applies to the call result, not to its receiver.
			prefix := b.kotlinCompletion && childToken(n, "!") && n.Parent() != nil && b.kind(n.Parent()) == "navigation_expression"
			if !prefix && (!b.kotlin || !childToken(n, "!!")) {
				return nil
			}
			n = b.field(n, "argument")
		case "generic_function", "instance_expression", "call_expression", "parenthesized_expression", "generic_type", "postfix_expression":
			n = n.NamedChild(0)
		case "identifier", "type_identifier", "operator_identifier", "this", "this_expression", "super", "super_expression":
			if b.identifiers == nil {
				return b.at(b.position(n.StartPosition()))
			}
			return b.identifiers[n.StartByte()]
		default:
			return nil
		}
	}
	return nil
}

func (b *builder) addReference(n, p *node, parentKind, owner string) {
	start, end := n.ByteRange()
	if start == end || n.IsMissing() {
		return
	}
	r := &reference{scalaTerm: b.scala && (b.kind(n) == "identifier" || b.kind(n) == "operator_identifier"), name: strings.Trim(string(b.src[start:end]), "`"), owner: owner, span: b.span(n), decl: b.declarations[start], implicit: b.implicit}
	var receiver *node
	switch parentKind {
	case "field_expression":
		if id := b.field(p, "field"); id != nil && id.StartByte() == start {
			receiver = b.field(p, "value")
		}
	case "method_reference":
		// In Helper::scale, scale belongs to Helper, not the enclosing class.
		if n.PrevNamedSibling() != nil {
			receiver = p.NamedChild(0)
		}
	case "method_invocation", "field_access":
		field := "name"
		if parentKind == "field_access" {
			field = "field"
		}
		id := b.field(p, field)
		if id != nil && id.StartByte() == start {
			receiver = b.field(p, "object")
		}
	case "stable_identifier", "stable_type_identifier", "scoped_identifier", "scoped_type_identifier", "navigation_expression", "qualified_identifier", "user_type":
		receiver = n.PrevNamedSibling()
	}
	if receiver != nil {
		r.qualified = true
		r.receiver = b.expression(receiver)
	}
	b.identifiers[start] = r
	b.refs = append(b.refs, r)
}

// Arguments are visited after the callee. Attach their type hints on the
// way out of the call node, when every identifier is available.
func (b *builder) call(n *node) {
	// Kotlin trailing lambdas are arguments too. Select Gradle's Action
	// overload instead of the zero-argument or Groovy Closure overload.
	if b.gradle && child(n, "annotated_lambda") != nil {
		if r := b.expression(n); r != nil && b.testCall(r) {
			r.arguments = append(r.arguments, argument{literal: "Action"})
		}
		return
	}
	if b.kotlinCompletion && child(n, "annotated_lambda") != nil {
		if r := b.expression(n); r != nil {
			r.arguments = append(r.arguments, argument{literal: "Function"})
		}
		return
	}
	var args *node
	if !b.kotlin && !b.scala {
		args = b.field(n, "arguments")
	}
	if args == nil {
		args = child(n, "arguments", "argument_list", "value_arguments")
	}
	if args == nil && b.scala {
		// A Scala brace argument is still a call, not a reference to a
		// same-named type (e.g. Parser { input => ... }).
		if child(n, "block", "indented_block") != nil {
			if r := b.expression(n); r != nil {
				r.arguments = []argument{{}}
			}
		}
	}
	if args == nil {
		return
	}
	r := b.expression(n)
	if r == nil {
		return
	}
	count := args.NamedChildCount()
	r.arguments = make([]argument, 0, count)
	for i := uint(0); i < count; i++ {
		arg := args.NamedChild(i)
		if arg.IsExtra() {
			continue
		}
		var label *node
		if b.kind(arg) == "value_argument" && arg.NamedChildCount() > 0 {
			if b.kotlin && childToken(arg, "=") {
				label = child(arg, "identifier")
			}
			arg = arg.NamedChild(arg.NamedChildCount() - 1)
		}
		if b.scala && b.kind(arg) == "assignment_expression" {
			label = b.field(arg, "left")
			arg = b.field(arg, "right")
			if arg == nil {
				continue
			}
		}
		a := b.callArgument(arg)
		if label != nil && b.kind(label) == "identifier" {
			if b.kotlin || b.scala {
				a.name = strings.Trim(b.text(label), "`")
			}
			if id := b.identifiers[label.StartByte()]; id != nil && id != r {
				id.label, id.receiver = true, r
			}
		}
		r.arguments = append(r.arguments, a)
		if b.scala && count == 1 {
			b.scalaPlaceholder(r, arg)
		}
	}
}

func (b *builder) callArgument(arg *node) argument {
	a := argument{ref: b.expression(arg)}
	switch b.kind(arg) {
	case "string", "string_literal", "multiline_string_literal":
		a.literal = "String"
	case "true", "false", "boolean_literal":
		a.literal = "Boolean"
	case "character_literal":
		a.literal = "Char"
	case "integer_literal", "decimal_integer_literal", "number_literal":
		raw := strings.ToLower(b.text(arg))
		switch {
		case strings.HasSuffix(raw, "l"):
			a.literal = "Long"
		case strings.Contains(raw, "."):
			a.literal = "Double"
		default:
			a.literal = "Int"
		}
	case "object_creation_expression":
		if !b.groovy {
			a.literal = typeName(b.text(b.field(arg, "type")))
		}
	}
	return a
}

func sourceBuilder(f *file, src []byte) builder {
	b := builder{file: f, grammarInfo: f.grammar(), src: src, lines: []int{0}}
	for i := 0; i < len(src); {
		if src[i] < utf8.RuneSelf {
			if src[i] == '\n' {
				b.lines = append(b.lines, i+1)
			}
			i++
			continue
		}
		r, n := utf8.DecodeRune(src[i:])
		for j := utf16.RuneLen(r); j < n; j++ {
			b.excess = append(b.excess, i+j)
		}
		i += n
	}
	return b
}
