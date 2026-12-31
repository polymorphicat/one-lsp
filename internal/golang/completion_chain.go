package golang

import (
	"go/ast"
	"go/types"
	"strings"
)

// Limit extra work per request, including unsuccessful searches through
// wide or recursively embedded types. Direct completions have no such cap.
const (
	maxChainMembers = 512
	maxChainResults = 8
)

type chainSearch struct {
	pkg    *types.Package
	prefix string
	call   *ast.CallExpr
	info   *types.Info
	offer  func(string, types.Object)
	budget int
	count  int
}

func completionVisible(pkg *types.Package, obj types.Object) bool {
	return obj != nil && obj.Name() != "_" && (obj.Pkg() == nil || obj.Pkg() == pkg || obj.Exported())
}

// follow adds a single intermediate selector, either a field or a call
// requiring no arguments. A value returned by a call is never addressable.
func (s *chainSearch) follow(obj types.Object, addressable bool) {
	if s.budget <= 0 || !completionVisible(s.pkg, obj) {
		return
	}
	s.budget--
	t, path := obj.Type(), obj.Name()
	switch obj := obj.(type) {
	case *types.Func:
		sig := t.(*types.Signature)
		if sig.Params().Len() != 0 || sig.Results().Len() != 1 {
			return
		}
		t, path = sig.Results().At(0).Type(), path+"()"
	case *types.Var:
		if obj.Embedded() { // Its promoted members are already offered directly.
			return
		}
	default:
		return
	}

	// Enumerate potential names lazily instead of building a complete method
	// set for every field. Resolve matching names on the original receiver to
	// respect promotions, collisions, pointer receivers and instantiated types.
	visit := func(candidate types.Object) {
		s.budget--
		if !strings.HasPrefix(candidate.Name(), s.prefix) || !completionVisible(s.pkg, candidate) {
			return
		}
		if s.call != nil && !s.acceptsCall(candidate.Type()) {
			return
		}
		match, _, _ := types.LookupFieldOrMethod(t, addressable, s.pkg, candidate.Name())
		if match != candidate {
			return
		}
		s.offer(path+".", match)
		s.count++
		if s.count == maxChainResults {
			s.budget = 0
		}
	}
	seen := map[types.Type]bool{}
	var walk func(types.Type)
	walk = func(t types.Type) {
		if ptr, ok := t.Underlying().(*types.Pointer); ok {
			t = ptr.Elem()
		}
		t = types.Unalias(t)
		if seen[t] {
			return
		}
		seen[t] = true
		if named, ok := t.(*types.Named); ok {
			for m := range named.Methods() {
				if s.budget <= 0 {
					return
				}
				visit(m)
			}
		}
		switch u := t.Underlying().(type) {
		case *types.Interface:
			for m := range u.Methods() {
				if s.budget <= 0 {
					return
				}
				visit(m)
			}
		case *types.Struct:
			for f := range u.Fields() {
				if s.budget <= 0 {
					return
				}
				visit(f)
				if f.Embedded() && s.budget > 0 {
					walk(f.Type())
				}
			}
		}
	}
	walk(t)
}

// The edit retains the user's argument list. Check the call's arity,
// accounting for a sole multi-valued argument and variadic expansion.
func (s *chainSearch) acceptsCall(t types.Type) bool {
	sig, ok := t.Underlying().(*types.Signature)
	if !ok {
		return false
	}
	args, params := len(s.call.Args), sig.Params().Len()
	if s.call.Ellipsis.IsValid() {
		return sig.Variadic() && args == params
	}
	if args == 1 {
		if tuple, ok := s.info.TypeOf(s.call.Args[0]).(*types.Tuple); ok {
			args = tuple.Len()
		}
	}
	return args == params || sig.Variadic() && args >= params-1
}
