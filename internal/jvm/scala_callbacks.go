package jvm

import (
	"slices"
	"strings"
)

// Rebind abstract member types in the receiving subclass. A concrete type
// introduced by a method's own import must keep that declaration's scope.
func (idx *Index) scalaCallType(f *file, r *reference, decl *symbol, name string, depth int) string {
	if !r.qualified && r.owner != decl.owner {
		members := idx.scalaMember(decl.file, decl.owner, name, -1, false, map[string]bool{})
		if len(members) == 1 && members[0].isType() && strings.HasPrefix(members[0].signature, "type ") {
			return idx.scalaReceiverType(&symbol{file: f, selection: r.span, owner: r.owner, typ: name}, depth+1)
		}
	}
	return idx.scalaTypeIn(decl, name, depth+1)
}

// A concrete overload that accepts the actual argument outranks an
// unconstrained type variable. Refuse to guess for unrelated user types,
// ambiguous imports and incomplete types.
func (idx *Index) scalaSpecialized(f *file, r *reference, candidates []*symbol, depth int) *symbol {
	if len(candidates) != 2 || r.arity() != 1 || depth >= maxDepth {
		return nil
	}
	var concrete, generic *symbol
	for _, s := range candidates {
		if !s.file.scala || !s.callable() || len(s.params) != 1 || s.maxArgs != 1 || s.owner != candidates[0].owner {
			return nil
		}
		if g := s.file.generics[s]; len(g.params) == 1 && g.params[0] == s.params[0] {
			generic = s
		} else if len(g.params) == 0 {
			concrete = s
		}
	}
	if concrete == nil || generic == nil {
		return nil
	}
	want := idx.scalaCallType(f, r, concrete, concrete.params[0], depth+1)
	if want == "" {
		return nil
	}
	arg := r.arguments[0]
	if arg.literal != "" && arg.literal == want {
		return concrete
	}
	if arg.ref == nil {
		return nil
	}
	if arg.ref.name == "toList" && arg.ref.receiver != nil && arg.ref.arity() < 0 && literalFamily(want) != "" {
		// A String's toList produces a collection, never a scalar element.
		if strings.Contains(generic.signature, "["+generic.params[0]+"]") &&
			idx.receiver(f, arg.ref.receiver, depth+1) == "String" && len(idx.resolve(f, arg.ref, depth+1)) == 0 {
			return generic
		}
		return nil
	}
	values := idx.resolve(f, arg.ref, depth+1)
	if len(values) != 1 {
		return nil
	}
	value := values[0]
	typ := idx.scalaReceiverType(value, depth+1)
	if value.isType() {
		if arg.ref.arity() < 0 || value.static {
			return nil
		}
		typ = value.path()
	}
	if typ == want {
		return concrete
	}
	if actual, _ := idx.scalaOwner(f, typ, false); actual != nil {
		for _, base := range actual.bases {
			if idx.scalaTypeIn(actual, base, depth+1) == want {
				return concrete
			}
		}
	}
	return nil
}

// In xs.map(_.name) and xs op (_.name), the underscore is the function's
// input, not xs, the function's result or a lexical variable.
func (b *builder) scalaPlaceholder(fn *reference, n *node) {
	if b.kind(n) == "parenthesized_expression" && n.NamedChildCount() == 1 {
		n = n.NamedChild(0)
	}
	if b.kind(n) != "field_expression" {
		return
	}
	base := b.field(n, "value")
	if base == nil || b.kind(base) != "wildcard" {
		return
	}
	if field := b.expression(n); field != nil && field != fn {
		field.placeholder, field.receiver = true, fn
		fn.arguments[0].ref = nil
	}
}

func (idx *Index) scalaPlaceholderType(f *file, fn *reference, depth int) string {
	if fn == nil || fn.receiver == nil || depth >= maxDepth {
		return ""
	}
	methods := idx.resolve(f, fn, depth+1)
	if len(methods) != 1 || len(methods[0].params) != 1 {
		return ""
	}
	method := methods[0]
	arg, _, ok := strings.Cut(method.params[0], "=>")
	if !ok {
		return ""
	}
	arg = strings.TrimSpace(arg)
	owner, _ := idx.scalaOwner(method.file, method.owner, false)
	if owner == nil || slices.Contains(method.file.generics[method].params, arg) {
		return ""
	}
	slot := slices.Index(owner.file.generics[owner].params, arg)
	if slot < 0 {
		return idx.scalaTypeIn(method, arg, depth+1)
	}
	calls := idx.resolve(f, fn.receiver, depth+1)
	if len(calls) != 1 {
		return ""
	}
	decl := calls[0]
	if decl.typ == "" && decl.init != nil {
		returns := idx.resolve(decl.file, decl.init, depth+1)
		if len(returns) != 1 {
			return ""
		}
		decl = returns[0]
	}
	if idx.scalaReceiverType(decl, depth+1) != owner.path() {
		return ""
	}
	return idx.scalaCallType(f, fn.receiver, decl, decl.typeArgument(slot), depth+1)
}
