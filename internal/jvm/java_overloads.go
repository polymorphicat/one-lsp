package jvm

import (
	"slices"
	"strings"
)

// Erased parameter identities for Java overloads. Resolve a type in the file
// declaring it. Bare class names can refer to different packages, and a
// primitive and its boxed class are distinct signatures on the JVM.
func (idx *Index) parameterType(f *file, raw string) string {
	name := typeName(raw)
	if name == "" {
		return ""
	}
	dimensions := 0
	for strings.HasSuffix(name, "[]") {
		name = strings.TrimSpace(strings.TrimSuffix(name, "[]"))
		dimensions++
	}
	arrays := strings.Repeat("[]", dimensions)
	switch name {
	case "boolean", "byte", "short", "int", "long", "float", "double", "char":
		return name + arrays
	}
	if imported := f.imports[name]; imported != "" {
		name = imported
	}
	if f.kotlin || f.scala {
		if primitive := jvmPrimitive(strings.TrimPrefix(name, "kotlin.")); primitive != "" {
			if strings.HasSuffix(raw, "?") {
				return "java.lang." + simpleBox(primitive)
			}
			return primitive
		}
		if name == "kotlin.String" || name == "scala.String" {
			return "java.lang.String"
		}
	}
	if strings.Contains(name, ".") {
		return name + arrays
	}
	if paths := idx.paths(f, name); len(paths) != 0 {
		if len(paths) == 1 {
			return paths[0] + arrays
		}
		return ""
	}
	switch name {
	case "String", "Boolean", "Byte", "Short", "Integer", "Long", "Float", "Double", "Character", "Object", "CharSequence", "Number":
		return "java.lang." + name + arrays
	}
	// Unbound names include type parameters such as T. They cannot prove
	// that a method is independent of its superclass or interface.
	return ""
}

func jvmPrimitive(name string) string {
	switch name {
	case "Boolean", "Byte", "Short", "Int", "Long", "Float", "Double", "Char":
		return firstCase(name, false)
	}
	return ""
}

func simpleBox(primitive string) string {
	switch primitive {
	case "int":
		return "Integer"
	case "char":
		return "Character"
	}
	return firstCase(primitive, true)
}

func (s *symbol) javaMethod() bool {
	return s.kind == method && !s.file.kotlin && !s.file.scala && s.extension == ""
}

// Only prove distinctness. Unknown types, varargs, and projected accessors
// must never license a rename that could break an overriding method.
func (idx *Index) separateMethods(a, b *symbol) bool {
	if a.kind != method || b.kind != method || a.name != b.name || !a.javaMethod() && !b.javaMethod() ||
		a.maxArgs < 0 || b.maxArgs < 0 || a.extension != "" || b.extension != "" {
		return false
	}
	if a.maxArgs != b.maxArgs {
		return true
	}
	if len(a.params) != a.maxArgs || len(b.params) != b.maxArgs {
		return false
	}
	for i, t := range a.params {
		x, y := idx.parameterType(a.file, t), idx.parameterType(b.file, b.params[i])
		if x != "" && y != "" && x != y {
			return true
		}
	}
	return false
}

func (idx *Index) methodImplementation(base, candidate *symbol) bool {
	if base.kind != method || candidate.kind != method || base.name != candidate.name || base.maxArgs != candidate.maxArgs {
		return false
	}
	if !base.javaMethod() && !candidate.javaMethod() {
		return true
	}
	return !base.private && !candidate.private && !base.static && !candidate.static &&
		!idx.separateMethods(base, candidate)
}

// Mixed-language hierarchies can also introduce generated overloads.
// Allow independent renames only where we can trace all inherited calls.
func (idx *Index) independentJavaOverload(a, b *symbol) bool {
	return !a.file.groovy && !b.file.groovy && a.javaMethod() && b.javaMethod() && idx.separateMethods(a, b)
}

// A subclass may add an overload without overriding its inherited siblings.
// Avoid expanding an archive's hierarchy or looking up inherited constructors.
func (idx *Index) inheritedOverloads(f *file, owner, name string, args int, seen map[string]bool, direct []*symbol) []*symbol {
	if args == 0 || !direct[0].javaMethod() || direct[0].file.archive != "" || direct[0].name != name {
		return direct
	}
	out := direct
	for _, base := range idx.bases(f, owner) {
		for _, inherited := range idx.member(f, base, name, args, seen) {
			if inherited.private || slices.ContainsFunc(out, func(local *symbol) bool {
				return !idx.separateMethods(local, inherited)
			}) {
				continue
			}
			out = append(out, inherited)
		}
	}
	return out
}

// Prefer an exact known argument signature when several Java overloads
// share an arity. Otherwise preserve every possible target. Do not guess
// overload conversions from a partial call or the simple name of a class.
func (idx *Index) javaOverload(f *file, r *reference, candidates []*symbol, depth int) ([]*symbol, bool) {
	if r.arity() <= 0 {
		return nil, false
	}
	for _, s := range candidates {
		if !s.javaMethod() || s.file.archive != "" || s.maxArgs != r.arity() || len(s.params) != r.arity() || s.owner == s.file.pkg {
			return nil, false
		}
	}
	if depth >= maxDepth || len(r.arguments) > 128 {
		return candidates, true
	}
	args := make([]string, len(r.arguments))
	for i, a := range r.arguments {
		args[i] = idx.javaArgument(f, a, depth)
		if args[i] == "" {
			return candidates, true
		}
	}
	var matches []*symbol
	for _, s := range candidates {
		if idx.matchesArguments(s, args) {
			matches = append(matches, s)
		}
	}
	if len(matches) == 0 {
		return candidates, true
	}
	return matches, true
}

func (idx *Index) matchesArguments(s *symbol, args []string) bool {
	for i, param := range s.params {
		if idx.parameterType(s.file, param) != args[i] {
			return false
		}
	}
	return true
}

func (idx *Index) javaArgument(f *file, a argument, depth int) string {
	if a.literal != "" {
		if a.ref == nil || a.ref.name == "<string>" {
			if a.literal == "String" {
				return "java.lang.String"
			}
			if p := jvmPrimitive(a.literal); p != "" {
				return p
			}
		}
		return idx.parameterType(f, a.literal)
	}
	if a.ref == nil {
		return ""
	}
	targets := idx.resolve(f, a.ref, depth+1)
	if len(targets) != 1 {
		return ""
	}
	s := targets[0]
	if s.isType() {
		return s.path()
	}
	if s.typ == "" && s.init != nil {
		if s.init.name == "<string>" {
			return "java.lang.String"
		}
		return idx.receiver(s.file, s.init, depth+1)
	}
	// Local symbols omit Kotlin nullability. Do not choose a primitive
	// over its boxed overload when the declaration may be nullable.
	if s.file.kotlin && jvmPrimitive(s.typ) != "" && strings.Contains(s.signature, "?") {
		return ""
	}
	return idx.parameterType(s.file, s.typ)
}
