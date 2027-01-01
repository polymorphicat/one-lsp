package lexical

import (
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	ts "github.com/tree-sitter/go-tree-sitter"
)

type cppCall struct {
	id                                                    *ts.Node
	name, namespace, owner, classArg, explicit, expansion string
	constReceiver                                         bool
	args                                                  []string
}

func (s cppScope) call(n *ts.Node, depth int) cppCall {
	var call cppCall
	if n == nil || n.Kind() != "call_expression" || depth > 12 {
		return call
	}
	id, args := n.ChildByFieldName("function"), n.ChildByFieldName("arguments")
	if id == nil || args == nil || args.NamedChildCount() > 64 {
		return call
	}
	u := s.local
	switch id.Kind() {
	case "field_expression":
		typ := cppReceiver(s.infer(id.ChildByFieldName("argument"), depth+1), u.text(id.ChildByFieldName("operator")))
		typ, call.constReceiver = strings.CutPrefix(typ, "const ")
		typ = strings.TrimPrefix(typ, "::")
		call.owner, call.classArg, _ = strings.Cut(typ, "<")
		if call.owner == "" || strings.ContainsAny(call.classArg, ",<") {
			return cppCall{}
		}
		call.classArg = strings.TrimSuffix(call.classArg, ">")
		id = id.ChildByFieldName("field")
	case "qualified_identifier":
		start := id.StartByte()
		for id != nil && id.Kind() == "qualified_identifier" {
			id = id.ChildByFieldName("name")
		}
		if id == nil {
			return cppCall{}
		}
		call.namespace = strings.TrimPrefix(string(u.src[start:id.StartByte()]), "::")
	case "identifier", "template_function":
		call.namespace = u.enclosingNamespace(n)
	default:
		return call
	}
	if id != nil && (id.Kind() == "template_function" || id.Kind() == "template_method") {
		t := id.ChildByFieldName("arguments")
		if t == nil || t.NamedChildCount() != 1 || t.NamedChild(0).Kind() != "type_descriptor" || t.EndByte()-t.StartByte() > 512 {
			return cppCall{}
		}
		call.explicit = u.text(t.NamedChild(0))
		id = id.ChildByFieldName("name")
	}
	if id == nil || args.EndByte()-args.StartByte() > 4096 {
		return cppCall{}
	}
	name := u.text(id)
	if _, local := u.vars[u.locals[u.span(id)]]; local {
		return cppCall{}
	}
	call.id, call.name = id, name
	var raw []string
	for i := uint(0); i < args.NamedChildCount(); i++ {
		arg := args.NamedChild(i)
		if arg.IsExtra() {
			continue
		}
		typ := s.infer(arg, depth+1)
		if !strings.HasSuffix(typ, "*") {
			typ = strings.TrimPrefix(typ, "const ")
		}
		call.args = append(call.args, typ)
		raw = append(raw, u.text(arg))
	}
	if macro, ok := s.macro(call.name); ok && call.owner == "" && len(raw) == macro.arity {
		call.name = macro.target
		call.expansion = macro.target + "(" + strings.Join(raw, ", ") + ")"
	}
	return call
}

// Respect dot versus arrow on built-in pointers. User-defined operator->
// and other conversions need more than an exact type match.
func cppReceiver(typ, op string) string {
	if op == "->" {
		t, ok := strings.CutSuffix(typ, "*")
		if !ok {
			return ""
		}
		typ = t
	} else if op != "." {
		return ""
	}
	if strings.HasSuffix(typ, "*") {
		return ""
	}
	return typ
}

var cppFloatingLiteral = regexp.MustCompile(`^([0-9]+|[0-9]*\.[0-9]+|[0-9]+\.)([eE][-+]?[0-9]+)?([fFlL]?)$`)

func cppNumberType(text string) string {
	if len(text) > 128 {
		return ""
	}
	if strings.HasPrefix(text, "-") || strings.HasPrefix(text, "+") {
		text = text[1:]
	}
	if strings.ContainsAny(text, ".eE") && !strings.HasPrefix(text, "0x") && !strings.HasPrefix(text, "0X") {
		m := cppFloatingLiteral.FindStringSubmatch(text)
		if m == nil {
			return ""
		}
		switch m[3] {
		case "f", "F":
			return "float"
		case "l", "L":
			return "long double"
		}
		return "double"
	}
	digits := strings.TrimRight(text, "uUlL")
	suffix := strings.ToLower(text[len(digits):])
	// long is 32 bits on LLP64 platforms. Do not pick an overload when
	// the target ABI could change the type of this literal.
	bits, typ := 31, "int"
	switch suffix {
	case "":
	case "u":
		bits, typ = 32, "unsigned int"
	case "l":
		typ = "long"
	case "ul", "lu":
		bits, typ = 32, "unsigned long"
	case "ll":
		bits, typ = 63, "long long"
	case "ull", "llu":
		bits, typ = 64, "unsigned long long"
	default:
		return ""
	}
	if _, err := strconv.ParseUint(digits, 0, bits); err != nil {
		return ""
	}
	return typ
}

func (s cppScope) infer(n *ts.Node, depth int) string {
	if n == nil || depth > 12 {
		return ""
	}
	// A cyclic initializer or repeated use of an auto variable must not
	// expand recursively once for every occurrence of the same expression.
	cache := s.local.inferred
	if typ, ok := cache[n.Id()]; ok {
		return typ
	}
	cache[n.Id()] = ""
	typ := s.expressionType(n, depth)
	if len(typ) > 512 {
		return ""
	}
	cache[n.Id()] = typ
	return typ
}

func (s cppScope) expressionType(n *ts.Node, depth int) string {
	u := s.local
	switch n.Kind() {
	case "number_literal":
		return cppNumberType(u.text(n))
	case "true", "false":
		return "bool"
	case "string_literal":
		if strings.HasPrefix(u.text(n), "\"") {
			return "const char*"
		}
	case "char_literal":
		prefix, value, ok := strings.Cut(u.text(n), "'")
		if !ok || len(value) != 2 || !strings.HasSuffix(value, "'") {
			return ""
		}
		switch prefix {
		case "":
			return "char"
		case "L":
			return "wchar_t"
		case "u":
			return "char16_t"
		case "U":
			return "char32_t"
		}
	case "compound_literal_expression":
		return u.text(n.ChildByFieldName("type"))
	case "identifier":
		v := u.vars[u.locals[u.span(n)]]
		if strings.TrimPrefix(v.typ, "const ") == "auto" {
			typ := s.infer(v.value, depth+1)
			if v.typ == "const auto" && typ != "" && !strings.HasPrefix(typ, "const ") && !strings.HasSuffix(typ, "*") {
				return "const " + typ
			}
			return typ
		}
		return v.typ
	case "unary_expression":
		switch u.text(n.ChildByFieldName("operator")) {
		case "!":
			return "bool"
		case "+", "-":
			typ := strings.TrimPrefix(s.infer(n.NamedChild(0), depth+1), "const ")
			switch typ {
			case "char", "signed char", "unsigned char", "bool", "short", "unsigned short":
				return "int"
			case "int", "unsigned int", "long", "unsigned long", "long long", "unsigned long long", "float", "double", "long double":
				return typ
			}
		}
	case "parenthesized_expression":
		return s.infer(n.NamedChild(0), depth+1)
	case "call_expression":
		fn := n.ChildByFieldName("function")
		if fn != nil && (fn.Kind() == "primitive_type" || fn.Kind() == "type_identifier") {
			return u.text(fn)
		}
		if hit, typ := s.resolve(s.call(n, depth+1)); hit != nil {
			return hit.substitute(hit.result, typ)
		}
	}
	return ""
}

// A single free type parameter can appear directly or inside a template
// pattern, e.g. T read(const Value<T>&). Repeated deductions must agree.
func (fn *cppFunction) match(c cppCall) (string, bool) {
	if len(fn.types) != len(c.args) || c.constReceiver && !fn.constMethod {
		return "", false
	}
	if fn.classTemplate != (c.classArg != "") || c.explicit != "" && (fn.parameter == "" || fn.classTemplate) {
		return "", false
	}
	typ := c.explicit
	if fn.classTemplate {
		typ = c.classArg
	}
	for i, pattern := range fn.types {
		arg := c.args[i]
		if arg == "" || pattern == "" {
			return "", false
		}
		if fn.parameter != "" && typ == "" {
			switch {
			case pattern == fn.parameter:
				typ = arg
			case strings.HasSuffix(pattern, "<"+fn.parameter+">"):
				prefix := strings.TrimSuffix(pattern, fn.parameter+">")
				if strings.HasPrefix(arg, prefix) && strings.HasSuffix(arg, ">") {
					typ = strings.TrimSuffix(strings.TrimPrefix(arg, prefix), ">")
				}
			}
		}
		if fn.substitute(pattern, typ) != arg {
			return "", false
		}
	}
	return typ, fn.parameter == "" || typ != ""
}

var cppIdentifier = regexp.MustCompile(`[A-Za-z_][a-zA-Z_0-9]*`)

func (fn *cppFunction) substitute(text, typ string) string {
	if typ == "" || fn.parameter == "" {
		return text
	}
	if text == fn.parameter {
		return typ
	}
	return cppIdentifier.ReplaceAllStringFunc(text, func(id string) string {
		if id == fn.parameter {
			return typ
		}
		return id
	})
}

func (fn *cppFunction) signature(typ string) string {
	name := fn.namespace + fn.name
	if fn.owner != "" {
		qualifier := fn.owner
		if fn.classTemplate && typ != "" {
			qualifier += "<" + typ + ">"
		}
		name = qualifier + "::" + fn.name
	}
	if typ != "" && !fn.classTemplate {
		name += "<" + typ + ">"
	}
	sig := fn.substitute(fn.result, typ) + " " + name + fn.substitute(fn.args, typ)
	if fn.constMethod {
		sig += " const"
	}
	if typ != "" && !fn.classTemplate {
		return "template <> " + sig
	}
	return sig
}

// Require a visible declaration before the call. Optional includes can
// hide a competing overload, so an uncertain candidate blocks selection.
func (s cppScope) visible(fn *cppFunction, at protocol.Position) (bool, bool) {
	if fn.loc.URI == s.local.uri {
		return protocol.Compare(fn.loc.Range.Start, at) < 0, true
	}
	count := s.local.visibleImports(at)
	if count == len(s.local.imports) && !s.optional {
		return true, true
	}
	target := s.lookup.files[protocol.FilePath(fn.loc.URI)]
	reachable := s.lookup.headersThrough(s.local.file, count)
	if !slices.Contains(reachable, target) {
		return false, true
	}
	return true, s.lookup.definiteHeader(s.local.file, target, count, reachable)
}

// Match exact parameter types only. Among equally exact matches, prefer
// the non-const member on a mutable object, then a non-template function.
// An inaccessible or deleted best candidate invalidates the call.
func (s cppScope) resolve(c cppCall) (*cppFunction, string) {
	if c.id == nil {
		return nil, ""
	}
	at := s.local.span(c.id).Start
	records := 0
	for _, u := range s.units {
		if c.owner != "" {
			records += u.records[c.owner]
		}
		if records > 1 {
			return nil, ""
		}
		if _, unknown := slices.BinarySearch(u.pending, c.name); unknown {
			return nil, ""
		}
	}
	var found *cppFunction
	var typ string
	best, tie := 4, false
	for _, fn := range s.functions(c.owner, c.name) {
		if fn.owner == "" && fn.namespace != c.namespace {
			continue
		}
		visible, definite := s.visible(fn, at)
		if !visible {
			continue
		}
		if !definite || fn.unsupported {
			return nil, ""
		}
		deduced, ok := fn.match(c)
		if !ok {
			continue
		}
		rank := 0
		if !c.constReceiver && fn.constMethod {
			rank += 2
		}
		if !fn.classTemplate && fn.parameter != "" {
			rank++
		}
		switch {
		case rank < best:
			found, typ, best, tie = fn, deduced, rank, false
		case rank == best:
			tie = true
		}
	}
	if tie || found == nil || found.unavailable {
		return nil, ""
	}
	return found, typ
}

func (s cppScope) at(at protocol.Position) (*cppFunction, protocol.Range, string) {
	u := s.local
	offset, ok := protocol.Offset(string(u.src), at)
	if !ok || offset >= len(u.src) {
		return nil, protocol.Range{}, ""
	}
	node := u.tree.RootNode().NamedDescendantForByteRange(uint(offset), uint(offset+1))
	if node == nil || unknownNativeCondition(node, u.src, nil) {
		return nil, protocol.Range{}, ""
	}
	for _, fn := range u.funcs[u.text(node)] {
		if fn.loc.Range.Contains(at) {
			return fn, fn.loc.Range, fn.signature("")
		}
	}
	for n := node; n != nil; n = n.Parent() {
		if n.Kind() != "call_expression" {
			continue
		}
		c := s.call(n, 0)
		if c.id == nil || !u.span(c.id).Contains(at) {
			return nil, protocol.Range{}, ""
		}
		span := u.span(c.id)
		if c.expansion != "" {
			return nil, span, c.expansion
		}
		fn, deduced := s.resolve(c)
		if fn == nil {
			return nil, span, ""
		}
		return fn, span, fn.signature(deduced)
	}
	return nil, protocol.Range{}, ""
}
