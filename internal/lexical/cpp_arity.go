package lexical

import (
	"slices"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	ts "github.com/tree-sitter/go-tree-sitter"
)

// Keep the cheap lexical path for a single declaration. It still needs to
// distinguish f<T>(x) from a non-template f, and f() from f(int). These
// facts survive cache restore, but the binding is always checked against
// the current declaration so an unsaved header edit takes effect at once.
type cppArity struct {
	at       protocol.Position
	min, max uint8
	template bool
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
	b.arities = append(b.arities, cppArity{b.span(id).Start, count, count, explicit})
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
	signature, ok := target.arity(decl)
	if !ok {
		return true
	}
	return (!call.template || signature.template) && call.min >= signature.min && call.max <= signature.max
}

func (a cppArity) compare(b cppArity) int { return protocol.Compare(a.at, b.at) }
