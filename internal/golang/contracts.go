package golang

import (
	"go/types"
	"slices"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

// Match a generic contract in the queried receiver's type environment.
// For an open declaration, use its parameters with their constraints. Never
// call types.Implements on an uninstantiated generic type.
func contractArgs(t types.Type) []types.Type {
	n, ok := types.Unalias(t).(*types.Named)
	if !ok || n.TypeParams().Len() == 0 {
		return nil
	}
	if n.TypeArgs().Len() != 0 {
		return slices.Collect(n.TypeArgs().Types())
	}
	var args []types.Type
	for p := range n.TypeParams().TypeParams() {
		args = append(args, p)
	}
	return args
}

func contractType(n *types.Named, args []types.Type) *types.Named {
	if n.TypeParams().Len() == 0 || n.TypeArgs().Len() != 0 {
		return n
	}
	if len(args) == 0 {
		// A method may be independent of the receiver's parameters.
		args = contractArgs(n)
	}
	if len(args) != n.TypeParams().Len() {
		return nil
	}
	inst, err := types.Instantiate(nil, n, args, true)
	if err != nil {
		return nil
	}
	return inst.(*types.Named)
}

// A generic declaration has one physical location for every instantiation.
// Direct references include all uses of that declaration. Only calls with
// compatible receiver arguments can be associated dispatches.
func receiverArgs(obj types.Object) *types.TypeList {
	fn, ok := obj.(*types.Func)
	if !ok || fn.Signature().Recv() == nil {
		return nil
	}
	t := types.Unalias(fn.Signature().Recv().Type())
	if p, ok := t.(*types.Pointer); ok {
		t = types.Unalias(p.Elem())
	}
	if n, ok := t.(*types.Named); ok {
		return n.TypeArgs()
	}
	return nil
}

func compatibleArgs(want, got *types.TypeList) bool {
	if want.Len() != got.Len() {
		return false
	}
	for i := range want.Len() {
		x, y := want.At(i), got.At(i)
		if types.Identical(x, y) {
			continue
		}
		p, ok := x.(*types.TypeParam)
		if !ok {
			return false
		}
		bound, _ := p.Constraint().Underlying().(*types.Interface)
		if bound == nil || !resolvedContract(y) || !types.Satisfies(y, bound) {
			return false
		}
	}
	return true
}

// go/types represents unrelated missing types with the same Invalid basic
// type. Matching those placeholders does not prove a method-set relationship.
// Stop at named identities, inspecting their arguments but not their fields.
func resolvedContract(t types.Type) bool {
	switch t := types.Unalias(t).(type) {
	case nil:
		return false
	case *types.Basic:
		return t.Kind() != types.Invalid
	case *types.Named:
		if t.Underlying() == types.Typ[types.Invalid] {
			return false
		}
		for arg := range t.TypeArgs().Types() {
			if !resolvedContract(arg) {
				return false
			}
		}
	case *types.Signature:
		return resolvedContract(t.Params()) && resolvedContract(t.Results())
	case *types.Tuple:
		for v := range t.Variables() {
			if !resolvedContract(v.Type()) {
				return false
			}
		}
	case *types.Struct:
		for f := range t.Fields() {
			if !resolvedContract(f.Type()) {
				return false
			}
		}
	case *types.Interface:
		for embedded := range t.EmbeddedTypes() {
			if !resolvedContract(embedded) {
				return false
			}
		}
		for m := range t.Methods() {
			if !resolvedContract(m.Type()) {
				return false
			}
		}
	case *types.Map:
		return resolvedContract(t.Key()) && resolvedContract(t.Elem())
	case interface{ Elem() types.Type }:
		return resolvedContract(t.Elem())
	}
	return true
}

// Named declarations are candidates for implementation and rename. Impact can
// also reach a contract with no corresponding workspace type declaration, such
// as an anonymous parameter interface or an imported SDK interface.
func (idx *Index) contractTypes(args, embeddedArgs []types.Type, impactMethod string) []types.Type {
	var candidates []types.Type
	observed := make(map[types.Type]bool)
	hash := identifierHash(impactMethod)
	for path, s := range idx.files {
		calls := impactMethod != "" && s.mayContain(hash)
		if !calls && !slices.ContainsFunc(s.outline, func(item protocol.CallItem) bool { return item.Kind == 23 || item.Kind == 5 || item.Kind == 11 }) {
			continue
		}
		u := idx.checkedFile(path)
		if u == nil {
			continue
		}
		for _, r := range u.refs {
			if calls && r.call && r.obj.Name() == impactMethod {
				if fn, ok := r.obj.(*types.Func); ok && fn.Signature().Recv() != nil {
					t := fn.Signature().Recv().Type()
					if _, ok := t.Underlying().(*types.Interface); ok && !observed[t] {
						observed[t] = true
						candidates = append(candidates, t)
					}
				}
			}
			n, ok := r.obj.(*types.TypeName)
			if !ok || !r.decl || n.IsAlias() || n.Pkg() == nil || n.Parent() != n.Pkg().Scope() {
				continue
			}
			if t, ok := n.Type().(*types.Named); ok {
				if c := contractType(t, args); c != nil {
					candidates = append(candidates, c)
				}
				if len(embeddedArgs) > 0 && t.TypeParams().Len() > 0 {
					if c := contractType(t, embeddedArgs); c != nil {
						candidates = append(candidates, c)
					}
				}
			}
		}
	}
	return candidates
}
