package jvm

import "slices"

func (b *builder) javaParameters(s *symbol, params *node) []string {
	if params == nil {
		return nil
	}
	g := b.generics[s]
	for i, count := uint(0), params.NamedChildCount(); i < count && len(g.params) < 128; i++ {
		p := params.NamedChild(i)
		if b.kind(p) == "type_parameter" {
			g.params = append(g.params, b.text(child(p, "type_identifier")))
		}
	}
	b.setGenerics(s, g)
	return g.params
}

// Walk back from the selected method to its receiver. A result is either a
// one-based parameter in the current class or a concrete type whose imports
// belong to the declaration that supplied it.
type javaResult struct {
	slot int
	path string
}

// Completion needs a fully qualified path. Type checking can also recognize
// java.lang scalars in a project without a loaded JDK.
type javaArgumentResolver func(decl *symbol, name string) string

func (idx *Index) javaGenericResult(f *file, r *reference, method *symbol, depth int, resolve javaArgumentResolver) string {
	if r.arity() < 0 {
		return ""
	}
	owner := r.owner
	var value *symbol
	if r.qualified && r.receiver != nil && r.receiver.name != "this" && r.receiver.name != "super" {
		values := idx.resolve(f, r.receiver, depth+1)
		if len(values) != 1 {
			return ""
		}
		value = values[0]
		owner = idx.typePath(value.file, value.typ, false)
		if value.isType() && r.receiver.arity() >= 0 {
			owner = value.path()
		}
	}
	if owner == "" {
		return ""
	}
	steps := 64
	result, ok := idx.javaInheritedResult(f, owner, method, depth, &steps, resolve)
	if !ok {
		return ""
	}
	if result.slot != 0 && value != nil && !value.isType() {
		return resolve(value, value.typeArgument(result.slot-1))
	}
	return result.path
}

// A free type variable may shadow a class in the declaring file. Bound
// the scope check even for generated files with many generic methods.
func (idx *Index) javaConcreteArgument(decl *symbol, name string) string {
	if name == "" || decl.file.javaTypeVariable(decl.selection.Start, name) {
		return ""
	}
	return idx.typePath(decl.file, name, false)
}

func (f *file) javaTypeVariable(at Position, name string) bool {
	if len(f.generics) > 1024 {
		return true
	}
	for scope, g := range f.generics {
		if scope.extent.Contains(at) && slices.Contains(g.params, name) {
			return true
		}
	}
	return false
}

// Count edges as well as depth so that a diamond or a cycle cannot amplify
// the lookup. Ambiguous declarations and conflicting paths fail closed.
func (idx *Index) javaInheritedResult(f *file, owner string, method *symbol, depth int, steps *int, resolve javaArgumentResolver) (javaResult, bool) {
	if depth > maxDepth || *steps <= 0 {
		return javaResult{}, false
	}
	pkg, name := split(owner)
	var decl *symbol
	for _, candidate := range idx.sourceGroup(f, pkg, name) {
		if !candidate.isType() {
			continue
		}
		if decl != nil || candidate.file.kotlin || candidate.file.scala {
			return javaResult{}, false
		}
		decl = candidate
	}
	if decl == nil {
		return javaResult{}, true
	}
	if owner == method.owner {
		return javaResult{slot: int(method.resultParam)}, decl.file == method.file
	}
	g := decl.file.generics[decl]
	var result javaResult
	for i, base := range decl.bases {
		*steps--
		paths := idx.paths(decl.file, base)
		if *steps < 0 || len(paths) > 1 {
			return javaResult{}, false
		}
		if len(paths) == 0 {
			continue
		}
		next, ok := idx.javaInheritedResult(f, paths[0], method, depth+1, steps, resolve)
		if !ok {
			return javaResult{}, false
		}
		if next.slot != 0 {
			if i >= len(g.bases) || next.slot > len(g.bases[i]) {
				return javaResult{}, false
			}
			arg := g.bases[i][next.slot-1]
			next = javaResult{slot: slices.Index(g.params, arg) + 1}
			if next.slot == 0 {
				next.path = resolve(decl, arg)
				if next.path == "" {
					return javaResult{}, false
				}
			}
		}
		if next != (javaResult{}) {
			if result != (javaResult{}) && result != next {
				return javaResult{}, false
			}
			result = next
		}
	}
	return result, true
}
