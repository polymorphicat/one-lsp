package lexical

import (
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	ts "github.com/tree-sitter/go-tree-sitter"
)

// Paths start with a declaration in this file or a literal @import. Keeping
// the steps, not a resolved URI, lets edits in a supplier change a call in
// an unchanged (and possibly cached) consumer.
const (
	zigMember   = "\x00zig"
	zigStep     = "\x00"
	zigSelf     = "."
	zigCall     = "()"
	zigInstance = "*"
)

type zigFile struct {
	decls    map[string]*zigDecl
	literals literalArguments
}

type zigDecl struct {
	span   protocol.Range
	kind   int
	public bool
	// The type or alias expression, or the result type of a function.
	value  string
	params []string
}

type zigScanner struct {
	*builder
	// Locals do not escape the syntax walk. Expressions that use them store
	// a compact root-relative path, including the lexical alias they used.
	paths map[protocol.Range]string
}

type zigScope struct {
	*scope
	owner      string
	result     string
	resultType string
}

func (s zigScope) child() zigScope {
	s.scope = &scope{parent: s.scope}
	return s
}

func (b *builder) scanZig(root *ts.Node) {
	b.zig = &zigFile{decls: make(map[string]*zigDecl)}
	z := zigScanner{b, make(map[protocol.Range]string)}
	z.container(root, zigScope{scope: b.top})
}

func zigJoin(owner, name string) string {
	if owner == "" {
		return name
	}
	return owner + "." + name
}

func zigAppend(path, step string) string {
	if path == "" || step == "" || len(path)+len(step) > 1024 || strings.ContainsAny(step, zigStep+".") {
		return ""
	}
	return path + zigStep + step
}

func zigChild(n *ts.Node, kind string) *ts.Node {
	for i := uint(0); i < n.ChildCount(); i++ {
		child := n.Child(i)
		if child.Kind() == kind {
			return child
		}
	}
	return nil
}

// Zig also parses ordinary assignments as variable_declaration. Require a
// real declaration keyword before introducing a binding.
func zigVariable(n *ts.Node) *ts.Node {
	for i := uint(0); i < n.ChildCount(); i++ {
		child := n.Child(i)
		switch child.Kind() {
		case "const", "var":
			if id := child.NextNamedSibling(); id != nil && id.Kind() == "identifier" {
				return id
			}
			return nil
		case "identifier", "field_expression", "=":
			return nil
		}
	}
	return nil
}

// null and undefined are unnamed grammar tokens, so walk siblings rather
// than named siblings when looking for an initializer or returned value.
func zigAfter(token *ts.Node) *ts.Node {
	if token != nil {
		for value := token.NextSibling(); value != nil; value = value.NextSibling() {
			if !value.IsExtra() && value.Kind() != ";" {
				return value
			}
		}
	}
	return nil
}

func zigInit(n *ts.Node) *ts.Node {
	return zigAfter(zigChild(n, "="))
}

func zigContainerKind(n *ts.Node) int {
	if n != nil {
		switch n.Kind() {
		case "struct_declaration", "union_declaration", "opaque_declaration":
			return 23
		case "enum_declaration":
			return 10
		}
	}
	return 0
}

func (z *zigScanner) declare(n *ts.Node, s zigScope) *zigDecl {
	id := n.ChildByFieldName("name")
	public := zigChild(n, "pub") != nil
	kind := 12
	switch n.Kind() {
	case "variable_declaration":
		id = zigVariable(n)
		kind = zigContainerKind(zigInit(n))
		if kind == 0 {
			kind = 14
			if zigChild(n, "var") != nil {
				kind = 13
			}
		}
	case "container_field":
		kind, public = 8, true
		if n.Parent().Kind() == "enum_declaration" {
			kind = 22
		}
	case "function_declaration":
	default:
		return nil
	}
	if id == nil || id.Kind() != "identifier" || id.IsMissing() {
		return nil
	}
	name := z.text(id)
	if name == "_" || strings.ContainsAny(name, ".\x00") || len(name)+len(s.owner) > 1024 {
		return nil
	}
	key := zigJoin(s.owner, name)
	span := z.span(id)
	decl := &zigDecl{span: span, kind: kind, public: public}
	z.outline = append(z.outline, symbol{key, kind, span})
	z.reference(id, binding{span: span})
	// Field names belong to the value, not to the enclosing lexical scope.
	if kind != 8 && kind != 22 {
		z.declareBinding(s.scope, name, span, binding{span: span})
	}
	z.paths[span] = key
	if _, duplicate := z.zig.decls[key]; duplicate {
		z.zig.decls[key] = &zigDecl{}
		z.exports[key] = binding{module: ambiguous}
	} else {
		z.zig.decls[key] = decl
		if public {
			z.exports[key] = binding{span: span}
		}
	}
	return decl
}

// Unlike locals, namespace declarations are visible before their definition.
func (z *zigScanner) container(n *ts.Node, s zigScope) {
	declarations := make(map[uintptr]*zigDecl)
	for i := uint(0); i < n.NamedChildCount(); i++ {
		child := n.NamedChild(i)
		if decl := z.declare(child, s); decl != nil {
			declarations[child.Id()] = decl
		}
	}
	for i := uint(0); i < n.NamedChildCount(); i++ {
		child := n.NamedChild(i)
		decl := declarations[child.Id()]
		switch {
		case decl == nil:
			z.walk(child, s, "")
		case child.Kind() == "function_declaration":
			z.function(child, s.child(), decl)
		default:
			decl.value = z.initializer(child, s, z.paths[decl.span])
		}
	}
}

func (z *zigScanner) local(id *ts.Node, s zigScope, path string) {
	if id == nil || id.IsMissing() || id.Kind() != "identifier" || z.text(id) == "_" {
		return
	}
	z.define(id, s.scope, 13, "")
	if path != "" {
		z.paths[z.span(id)] = path
	}
}

func (z *zigScanner) function(n *ts.Node, s zigScope, decl *zigDecl) {
	if params := zigChild(n, "parameters"); params != nil {
		for i := uint(0); i < params.NamedChildCount(); i++ {
			param := params.NamedChild(i)
			if param.IsExtra() {
				continue
			}
			typ := param.ChildByFieldName("type")
			z.local(param.ChildByFieldName("name"), s, zigAppend(z.walk(typ, s, ""), zigInstance))
			decl.params = append(decl.params, z.text(typ))
		}
	}
	typ := n.ChildByFieldName("type")
	s.resultType = z.text(typ)
	s.result = z.walk(typ, s, "")
	decl.value = zigAppend(s.result, zigInstance)
	body := n.ChildByFieldName("body")
	if s.resultType == "type" {
		// A common generic factory returns a single anonymous container.
		// Its member names are static even if field types depend on comptime.
		if value := zigFactory(body); value != nil {
			s.owner = zigJoin(z.paths[decl.span], zigCall)
			decl.value = s.owner
			z.container(value, s)
			return
		}
	}
	z.walk(body, s, "")
}

func zigFactory(body *ts.Node) *ts.Node {
	if body == nil {
		return nil
	}
	var result *ts.Node
	for i := uint(0); i < body.NamedChildCount(); i++ {
		child := body.NamedChild(i)
		if child.IsExtra() {
			continue
		}
		if result != nil || child.Kind() != "expression_statement" {
			return nil
		}
		ret := zigChild(child, "return_expression")
		if ret == nil {
			return nil
		}
		result = zigAfter(zigChild(ret, "return"))
		if zigContainerKind(result) == 0 {
			return nil
		}
	}
	return result
}

func (z *zigScanner) initializer(n *ts.Node, s zigScope, key string) string {
	typ := n.ChildByFieldName("type")
	if key != "" && zigContainerKind(typ) != 0 {
		child := s.child()
		child.owner = key
		z.container(typ, child)
		z.walk(zigInit(n), s, key)
		return ""
	}
	expected := z.walk(typ, s, "")
	value := zigInit(n)
	if value != nil && key != "" && zigContainerKind(value) != 0 {
		child := s.child()
		child.owner = key
		z.container(value, child)
		return ""
	}
	result := z.walk(value, s, expected)
	if typ == nil {
		return result
	}
	z.checkLiteral(z.text(typ), value, "zig.assignment")
	return zigAppend(expected, zigInstance)
}

func (z *zigScanner) builtin(n *ts.Node, s zigScope) string {
	switch z.text(n.NamedChild(0)) {
	case "@This":
		if s.owner == "" {
			return zigSelf
		}
		return s.owner
	case "@import":
		args := zigChild(n, "arguments")
		if args == nil || args.NamedChildCount() != 1 {
			return ""
		}
		value := args.NamedChild(0)
		if value.Kind() != "string" || value.NamedChildCount() != 1 || value.NamedChild(0).Kind() != "string_content" {
			return ""
		}
		spec := z.text(value.NamedChild(0))
		if !strings.HasSuffix(spec, ".zig") || strings.Contains(spec, zigStep) {
			return ""
		}
		z.module(value, spec)
		return "@" + spec
	}
	z.children(n, s, "")
	return ""
}

func (z *zigScanner) children(n *ts.Node, s zigScope, expected string) {
	var condition, arrow *ts.Node
	switch n.Kind() {
	case "if_statement", "if_expression", "while_statement", "while_expression":
		condition = n.ChildByFieldName("condition")
	case "switch_case":
		arrow = zigChild(n, "=>")
		// Only one tagged union arm fixes the capture's field type.
		if n.NamedChildCount() == 3 && n.NamedChild(0).Kind() == "field_expression" && n.NamedChild(1).Kind() == "payload" {
			condition = n.NamedChild(0)
		}
	}
	var captured string
	for i := uint(0); i < n.NamedChildCount(); i++ {
		child := n.NamedChild(i)
		if arrow != nil && child.StartByte() >= arrow.EndByte() {
			expected = ""
		}
		if child.Kind() == "payload" {
			// Capture names are limited to the following branch.
			branch := s.child()
			for j := uint(0); j < child.NamedChildCount(); j++ {
				z.local(child.NamedChild(j), branch, captured)
				captured = ""
			}
			for i+1 < n.NamedChildCount() {
				i++
				body := n.NamedChild(i)
				if body.IsExtra() {
					continue
				}
				z.walk(body, branch, expected)
				break
			}
			continue
		}
		path := z.walk(child, s, expected)
		if condition != nil && child.Id() == condition.Id() {
			captured = path
		}
	}
}

func (z *zigScanner) walk(n *ts.Node, s zigScope, expected string) string {
	if n == nil || n.IsExtra() || n.IsMissing() {
		return ""
	}
	switch n.Kind() {
	case "identifier":
		name := z.text(n)
		if name == "_" {
			return ""
		}
		z.use(n, s.scope, name, "")
		if target, ok := s.lookup(name); ok {
			return z.paths[target.span]
		}
	case "builtin_function":
		return z.builtin(n, s)
	case "variable_declaration":
		if id := zigVariable(n); id != nil {
			z.local(id, s, z.initializer(n, s, ""))
		} else {
			z.children(n, s, "")
		}
	case "switch_expression":
		var subject string
		for i := uint(0); i < n.NamedChildCount(); i++ {
			child := n.NamedChild(i)
			switch {
			case child.IsExtra():
			case child.Kind() == "switch_case":
				z.children(child, s, subject)
			default:
				subject = z.walk(child, s, "")
			}
		}
	case "block":
		z.children(n, s.child(), "")
	case "return_expression":
		value := zigAfter(zigChild(n, "return"))
		z.checkLiteral(s.resultType, value, "zig.return")
		z.walk(value, s, s.result)
	case "field_expression":
		base := expected
		if object := n.ChildByFieldName("object"); object != nil {
			base = z.walk(object, s, "")
		}
		member := n.ChildByFieldName("member")
		path := zigAppend(base, z.text(member))
		if path != "" {
			z.reference(member, binding{module: zigMember, name: path})
		}
		return path
	case "call_expression":
		fn := n.ChildByFieldName("function")
		if fn == nil {
			return ""
		}
		path := z.walk(fn, s, expected)
		for i := uint(0); i < n.NamedChildCount(); i++ {
			if arg := n.NamedChild(i); arg.Id() != fn.Id() {
				z.walk(arg, s, "")
			}
		}
		z.callLiterals(n, fn)
		return zigAppend(path, zigCall)
	case "struct_initializer":
		path := z.walk(n.NamedChild(0), s, "")
		z.walk(zigChild(n, "initializer_list"), s, path)
		return zigAppend(path, zigInstance)
	case "anonymous_struct_initializer", "initializer_list":
		z.children(n, s, expected)
	case "assignment_expression":
		lhs := z.walk(n.ChildByFieldName("left"), s, expected)
		z.walk(n.ChildByFieldName("right"), s, lhs)
	case "error_union_type":
		z.walk(n.ChildByFieldName("error"), s, "")
		return z.walk(n.ChildByFieldName("ok"), s, expected)
	case "parenthesized_expression", "try_expression", "nullable_type", "dereference_expression", "null_coercion_expression":
		return z.walk(n.NamedChild(0), s, expected)
	case "pointer_type", "unary_expression":
		if n.NamedChildCount() > 0 {
			return z.walk(n.NamedChild(n.NamedChildCount()-1), s, expected)
		}
	case "binary_expression":
		left := z.walk(n.ChildByFieldName("left"), s, expected)
		z.walk(n.ChildByFieldName("right"), s, "")
		if zigChild(n, "orelse") != nil {
			return left
		}
	default:
		z.children(n, s, "")
	}
	return ""
}
