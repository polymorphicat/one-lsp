package lexical

import (
	"github.com/polymorphicat/one-lsp/internal/protocol"
	ts "github.com/tree-sitter/go-tree-sitter"
)

// These facts are local to one diagnostic request. Use declaration locations
// from the lexical index so that a shadowing variable never inherits a type.
type nativeArgumentFacts struct {
	idx      *Index
	file     *file
	headers  []*file
	bindings map[protocol.Position]protocol.Position
	locals   map[protocol.Position]nativeVariable
	src      []byte
	pos      func(int) protocol.Position
}

type nativeVariable struct {
	block uintptr
	kind  string
}

// A local declaration can hide a second overload or a macro from an
// included file in the lexical lookup. Count all visible exports first.
func (a *nativeArgumentFacts) exportCount(name string) int {
	if a.headers == nil {
		a.headers = (nativeLookup{Index: a.idx}).headers(a.file)
	}
	count := 0
	for _, f := range a.headers {
		if exp, ok := f.exports[name]; ok {
			if exp.module != "" || count != 0 {
				return 2
			}
			count++
		}
	}
	return count
}

// Accept direct declarations in a block or in its function parameter list.
// Keep its block identity to avoid crossing lambdas and other scopes whose
// bindings (such as init-captures) the native index does not represent.
func (a *nativeArgumentFacts) declaration(decl *ts.Node) {
	block := decl.Parent()
	switch decl.Kind() {
	case "declaration":
		if block.Kind() != "compound_statement" {
			return
		}
	case "parameter_declaration":
		if block.Kind() != "parameter_list" || block.Parent().Kind() != "function_declarator" {
			return
		}
		fn := block.Parent().Parent()
		if fn.Kind() != "function_definition" {
			return
		}
		block = fn.ChildByFieldName("body")
		if block == nil {
			return
		}
	default:
		return
	}
	// A pointer to a class or enum can find another overload through
	// argument-dependent lookup in the pointee's namespace.
	typ := decl.ChildByFieldName("type")
	if typ == nil || typ.Kind() != "primitive_type" && typ.Kind() != "sized_type_specifier" {
		return
	}

	base := typ.Utf8Text(a.src)
	for i := uint(0); i < decl.ChildCount(); i++ {
		if decl.FieldNameForChild(uint32(i)) != "declarator" {
			continue
		}
		d := decl.Child(i)
		if d.Kind() == "init_declarator" {
			d = d.ChildByFieldName("declarator")
		}
		if d == nil {
			continue
		}
		var kind string
		switch d.Kind() {
		case "pointer_declarator":
			d = d.ChildByFieldName("declarator")
			kind = "pointer"
			if a.file.lang == "c" {
				kind = cPointerType(base)
			}
		case "identifier":
			if a.file.lang == "c" && numericType(base) {
				kind = base
			}
		}
		if kind == "" || d == nil || d.Kind() != "identifier" {
			continue
		}
		if a.locals == nil {
			a.locals = map[protocol.Position]nativeVariable{}
			a.bindings = map[protocol.Position]protocol.Position{}
			for _, r := range a.file.refs {
				if r.target.module == "" {
					a.bindings[r.span.Start] = r.target.span.Start
				}
			}
		}
		a.locals[a.pos(int(d.StartByte()))] = nativeVariable{block: block.Id(), kind: kind}
	}
}

func (a *nativeArgumentFacts) variable(fn, arg *ts.Node, block uintptr) string {
	target, ok := a.bindings[a.pos(int(arg.StartByte()))]
	v, found := a.locals[target]
	if !ok || !found || a.exportCount(arg.Utf8Text(a.src)) != 0 {
		return ""
	}
	if a.file.lang == "cpp" && v.block != block {
		return ""
	}
	// Check only free functions. Member overloads are outside the export
	// table and a bare method name may refer to the implicit object.
	if local, ok := a.bindings[a.pos(int(fn.StartByte()))]; ok {
		exp, ok := a.file.exports[fn.Utf8Text(a.src)]
		if !ok || exp.span.Start != local {
			return ""
		}
	}

	return v.kind
}

// Do not interpret the contents of an unexpanded macro as a real call.
func (a *nativeArgumentFacts) callBlock(call *ts.Node) uintptr {
	for n := call.Parent(); n != nil; n = n.Parent() {
		switch n.Kind() {
		case "expression_statement", "return_statement", "init_declarator", "declaration", "binary_expression", "parenthesized_expression":
		case "argument_list":
			if !a.nestedCArgument(n) {
				return 0
			}
		case "call_expression", "assignment_expression", "unary_expression", "conditional_expression", "if_statement", "while_statement", "do_statement":
			if a.file.lang != "c" {
				return 0
			}
		case "compound_statement":
			return n.Id()
		default:
			return 0
		}
	}
	return 0
}

// Only check a nested C call inside a known function. An enclosing
// macro can stringify, erase or reinterpret the inner expression.
func (a *nativeArgumentFacts) nestedCArgument(args *ts.Node) bool {
	fn := args.Parent().ChildByFieldName("function")
	if a.file.lang != "c" || fn == nil || fn.Kind() != "identifier" {
		return false
	}
	name := fn.Utf8Text(a.src)
	if a.exportCount(name) != 1 {
		return false
	}
	for _, h := range a.headers {
		if h.c != nil {
			if _, ok := h.c.heads[name]; ok {
				return true
			}
		}
	}
	return false
}
