package lexical

import (
	"context"
	"slices"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	ts "github.com/tree-sitter/go-tree-sitter"
)

// Keep the cheap lexical path for a single declaration. It still needs to
// distinguish f<T>(x) from a non-template f, and f() from f(int). These
// facts survive cache restore, but the binding is always checked against
// the current declaration so an unsaved header edit takes effect at once.
type cppArity struct {
	at               protocol.Position
	min, max         uint8
	template, method bool
}

// Preserve the original template bit on disk. Both flags still fit the
// same one-byte varint and the padding in the in-memory arity record.
func (a cppArity) flags() uint64 {
	var value uint64
	if a.template {
		value |= 1
	}
	if a.method {
		value |= 2
	}
	return value
}

func cppDestructor(params *ts.Node) *ts.Node {
	if params == nil || params.Parent() == nil {
		return nil
	}
	name := params.Parent().ChildByFieldName("declarator")
	for name != nil && name.Kind() == "qualified_identifier" {
		name = name.ChildByFieldName("name")
	}
	if name == nil || name.Kind() != "destructor_name" || name.HasError() {
		return nil
	}
	return name
}

// A destructor has a destructor_name, not an identifier to export. Index
// its body without manufacturing an extra binding for the class name.
func (b *builder) nativeFunctionBody(fn, params *ts.Node, inner *scope) {
	body := fn.ChildByFieldName("body")
	if body == nil {
		return
	}
	if b.lang != "cpp" || params.Parent() == nil {
		b.native(body, inner, "")
		return
	}
	first := len(b.arities)
	// Constructor arguments have the same parameter and implicit-object
	// scope as the body. The leading field name has a different lookup.
	if fn.ChildByFieldName("type") == nil {
		for i := uint(0); i < fn.NamedChildCount(); i++ {
			list := fn.NamedChild(i)
			if list.Kind() != "field_initializer_list" || list.HasError() {
				continue
			}
			for j := uint(0); j < list.NamedChildCount(); j++ {
				init := list.NamedChild(j)
				if init.Kind() != "field_initializer" || init.NamedChildCount() != 2 {
					continue
				}
				if args := init.NamedChild(1); args.Kind() == "argument_list" || args.Kind() == "initializer_list" {
					b.native(args, inner, "")
				}
			}
		}
	}
	b.native(body, inner, "")
	d := params.Parent().ChildByFieldName("declarator")
	if d != nil && d.Kind() == "qualified_identifier" || fn.Parent() != nil && fn.Parent().Kind() == "field_declaration_list" {
		for i := first; i < len(b.arities); i++ {
			b.arities[i].method = true
		}
	}
}

func (b *builder) cppCallSite(n *ts.Node) {
	id, args := n.ChildByFieldName("function"), n.ChildByFieldName("arguments")
	for id != nil && id.Kind() == "qualified_identifier" {
		id = id.ChildByFieldName("name")
	}
	if id == nil || args == nil || args.HasError() || args.NamedChildCount() > 254 {
		return
	}
	explicit := id.Kind() == "template_function"
	if explicit {
		id = id.ChildByFieldName("name")
	}
	if id == nil || id.Kind() != "identifier" {
		return
	}
	var count uint8
	for i := uint(0); i < args.NamedChildCount(); i++ {
		arg := args.NamedChild(i)
		if arg.Kind() == "parameter_pack_expansion" {
			return
		}
		if !arg.IsExtra() {
			count++
		}
	}
	b.arities = append(b.arities, cppArity{at: b.span(id).Start, min: count, max: count, template: explicit})
}

func (b *builder) cppParameters(decl, id, params *ts.Node) {
	if params.HasError() || params.NamedChildCount() > 254 {
		return
	}
	a := cppArity{at: b.span(id).Start}
	if p := decl.Parent(); p != nil && p.Kind() == "template_declaration" {
		a.template = true
	}
	for i := uint(0); i < params.ChildCount(); i++ {
		p := params.Child(i)
		switch p.Kind() {
		case "(", ")", ",", "comment":
		case "parameter_declaration":
			if params.NamedChildCount() == 1 && b.text(p) == "void" {
				continue
			}
			a.min++
			a.max++
		case "optional_parameter_declaration":
			a.max++
		case "...", "variadic_parameter_declaration":
			a.max = 255
			b.arities = append(b.arities, a)
			return
		default:
			return
		}
	}
	b.arities = append(b.arities, a)
}

func (f *file) arity(at protocol.Position) (cppArity, bool) {
	if f == nil || f.nativeDirectives == nil {
		return cppArity{}, false
	}
	i, ok := slices.BinarySearchFunc(f.arities, at, func(a cppArity, p protocol.Position) int { return protocol.Compare(a.at, p) })
	if !ok {
		return cppArity{}, false
	}
	return f.arities[i], true
}

func (f *file) validCPPCall(site protocol.Position, target *file, decl protocol.Position) bool {
	if f.lang != "cpp" {
		return true
	}
	call, ok := f.arity(site)
	if !ok {
		return true
	}
	// Plain reverse lookup cannot inspect the current class declaration.
	// Bare calls with an implicit object must go through CPPQuery first.
	if call.method && f != target {
		if r, found := f.refAt(site); found && r.target.module == included && !strings.Contains(r.target.name, "::") {
			return target.cppMacroAt(decl)
		}
	}
	return call.matches(target, decl)
}

func (call cppArity) matches(target *file, decl protocol.Position) bool {
	signature, ok := target.arity(decl)
	return !ok || (!call.template || signature.template) && call.min >= signature.min && call.max <= signature.max
}

func (f *file) cppMacroAt(at protocol.Position) bool {
	if f == nil {
		return false
	}
	return slices.ContainsFunc(f.outline, func(s symbol) bool { return s.kind == 14 && s.span.Start == at })
}

// Editing an apparent free function is unsafe when its callers may
// actually dispatch to a member. Reject both capture and partial edits.
func (idx *Index) cppImplicitUse(ctx context.Context, target *file, old, next string) bool {
	related := idx.RelatedFiles(protocol.FilePath(target.uri))
	lookup := nativeLookup{Index: idx, edges: map[*file][]*file{}}
	for path, f := range idx.files {
		if ctx.Err() != nil {
			return true
		}
		if related(path) && f.cppImplicitUse(old, next) && slices.Contains(lookup.headers(f), target) {
			return true
		}
	}
	return false
}

func (f *file) cppImplicitUse(old, next string) bool {
	if f.lang != "cpp" || f.nativeDirectives == nil {
		return false
	}
	for _, r := range f.refs {
		if r.target.module != included || r.target.name != old && r.target.name != next {
			continue
		}
		if a, ok := f.arity(r.span.Start); ok && a.method {
			return true
		}
	}
	return false
}

func (a cppArity) compare(b cppArity) int { return protocol.Compare(a.at, b.at) }
