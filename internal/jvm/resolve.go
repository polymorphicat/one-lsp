package jvm

import (
	"slices"
	"strings"
)

// Prefer the current Kotlin source set, then shared declarations. This is a
// tie-breaker for expect/actual duplicates, not a Gradle dependency graph.
func sourceRank(f *file, s *symbol) int {
	if !f.kotlin && s.file.kotlin && s.file.sourceSet == "jvm" {
		return 3
	}
	if f.sourceSet == s.file.sourceSet {
		return 2
	}
	if s.file.sourceSet == "common" {
		return 1
	}
	return 0
}

func visible(f *file, s *symbol) bool {
	return (!s.private && !s.file.gradle && s.file.build == "" && !strings.HasSuffix(s.file.uri, ".sbt")) || s.file.uri == f.uri
}

func (idx *Index) extensionFor(s *symbol, owner string) bool {
	receiver := strings.TrimSuffix(s.extension, "?")
	if receiver == owner && owner != "" {
		return true
	}
	if s.file.kotlin && strings.HasPrefix(owner, "kotlin.") && literalFamily(receiver) != "" && "kotlin."+receiver == owner {
		return true
	}
	for _, path := range idx.paths(s.file, receiver) {
		if path == owner || idx.derives(s.file, owner, path, map[string]bool{}) {
			return true
		}
	}
	return false
}

func (idx *Index) implicitOwner(f *file, r *reference) string {
	if r.implicit != "" {
		if paths := idx.paths(f, r.implicit); len(paths) == 1 {
			return paths[0]
		}
	}
	return r.owner
}

func (idx *Index) resolve(f *file, r *reference, depth int) []*symbol {
	targets := idx.resolveCandidates(f, r, depth)
	// A tied overload set is useful to type checking. It cannot
	// identify a declaration for navigation, references, or renaming.
	if len(targets) > 1 && (f.scala || f.groovy || slices.ContainsFunc(targets, func(s *symbol) bool { return s.file.groovy })) {
		return nil
	}
	return targets
}

func (idx *Index) resolveCandidates(f *file, r *reference, depth int) []*symbol {
	if r == nil || depth > maxDepth {
		return nil
	}
	if r.decl != nil {
		return []*symbol{r.decl}
	}
	if f.groovy && (r.groovyKind == groovyDynamic || r.groovyKind == groovyType && f.javaTypeVariable(r.span.Start, r.name)) {
		return nil
	}
	if r.label {
		// A named argument can share its spelling with the value supplied
		// by the caller. Only a declaration on the callee can bind the label.
		var out []*symbol
		for _, callee := range idx.resolve(f, r.receiver, depth+1) {
			for _, s := range callee.file.symbols {
				if s.name == r.name && (s.kind == variable && s.scope == callee.extent ||
					callee.isType() && s.kind == field && s.owner == callee.path()) {
					out = append(out, s)
				}
			}
		}
		return out
	}
	owner := idx.implicitOwner(f, r)
	static := false
	if r.qualified {
		if f.scala && r.placeholder {
			owner = idx.scalaPlaceholderType(f, r.receiver, depth+1)
		} else {
			owner, static = idx.receiverInfo(f, r.receiver, depth+1)
		}
		// Never rebind e.g. items[0].run() to the enclosing type's run().
		if owner == "" {
			if f.groovy {
				return idx.groovyQualifiedType(f, r)
			}
			if lib := idx.binding(f); lib != nil {
				path := r.name
				for parent := r.receiver; parent != nil; parent = parent.receiver {
					path = join(parent.name, path)
				}
				if lib.classes.Has(path) || idx.known(f, path) {
					return idx.lookup(f, path, -1)
				}
			}
			return nil
		}
	} else {
		if r.name == "this" {
			return idx.lookup(f, owner, -1)
		}
		if s := f.local(r.name, r.span.Start); s != nil && r.groovyKind != groovyType {
			return []*symbol{s}
		}
		if f.scala {
			if site, found := f.scalaImportAt(r); found {
				if site == nil {
					return nil
				}
				return idx.scalaImported(f, site, r, depth)
			}
		}
	}
	if r.qualified || owner != f.pkg && !r.groovyClosure {
		var direct []*symbol
		if f.groovy && idx.groovyAmbiguousOwner(f, owner) {
			return nil
		}
		if f.scala {
			direct = idx.scalaLookup(f, r, owner, static)
		} else {
			direct = idx.member(f, owner, r.name, r.arity(), map[string]bool{})
		}
		if static {
			direct = slices.DeleteFunc(direct, func(s *symbol) bool {
				return s.needsInstance() || (f.groovy || s.file.groovy) && !s.static && (s.kind == method || s.kind == field)
			})
		}
		if matches := idx.selectTargets(f, r, direct, depth); len(matches) > 0 {
			return matches
		}
		if r.qualified && !f.kotlin && !f.scala {
			return nil
		}
	}
	var found []*symbol
	for _, p := range idx.paths(f, r.name) {
		for _, s := range idx.lookup(f, p, r.arity()) {
			if s.needsInstance() {
				continue
			}
			if s.extension != "" && (f.kotlin && !s.file.scala || f.scala && s.file.scala) {
				if !idx.extensionFor(s, owner) {
					continue
				}
			} else if r.qualified {
				continue
			}
			found = append(found, s)
		}
	}
	return idx.selectTargets(f, r, found, depth)
}

func simpleType(typ string) string {
	_, typ = split(typeName(typ))
	switch typ {
	case "int", "Integer":
		return "Int"
	case "char", "Character":
		return "Char"
	case "boolean", "double", "float", "long", "byte", "short":
		return firstCase(typ, true)
	}
	return typ
}

func (idx *Index) argType(f *file, a argument, depth int) string {
	if a.literal != "" {
		return simpleType(a.literal)
	}
	if a.ref == nil || depth > maxDepth {
		return ""
	}
	var name string
	for _, s := range idx.resolve(f, a.ref, depth+1) {
		t := s.typ
		if s.isType() {
			t = s.name
		}
		if pat, ok := s.file.patterns[s]; ok {
			t = idx.scalaPatternType(s, pat, depth+1)
		} else if t == "" && s.init != nil {
			t = idx.receiver(s.file, s.init, depth+1)
		}
		t = simpleType(t)
		if name != "" && name != t {
			return ""
		}
		name = t
	}
	return name
}

// The common positional call uses a nil mapping. Use the declaration's
// own labels to align each overload, without reordering the call's spans.
type parameterOrder []int

func (order parameterOrder) at(i int) int {
	if order == nil {
		return i
	}
	return order[i]
}

func (s *symbol) order(args []argument) (parameterOrder, bool) {
	if len(s.formals) == 0 || s.maxArgs < 0 || len(s.formals) > 128 ||
		!slices.ContainsFunc(args, func(a argument) bool { return a.name != "" }) {
		return nil, true
	}
	if len(args) > len(s.formals) {
		return nil, false
	}
	order := make(parameterOrder, len(args))
	var seen [128]bool
	for i, a := range args {
		j := i
		if a.name != "" {
			j = slices.IndexFunc(s.formals, func(p namedFormal) bool { return p.name == a.name })
		}
		if j < 0 || seen[j] {
			return nil, false
		}
		order[i], seen[j] = j, true
	}
	for j, p := range s.formals {
		if !seen[j] && !p.optional {
			return nil, false
		}
	}
	return order, true
}

// Keep ties for unknown types. Resolving arguments lazily avoids recursively
// evaluating nested calls on the common path with a single candidate.
func (idx *Index) selectTargets(f *file, r *reference, candidates []*symbol, depth int) []*symbol {
	if f.groovy {
		return slices.DeleteFunc(candidates, func(s *symbol) bool { return !idx.groovyAccepts(f, r, s) })
	}
	candidates = slices.DeleteFunc(candidates, func(s *symbol) bool {
		if !visible(f, s) {
			return true
		}
		if f.scala && r.scalaTerm && r.arity() > 0 && s.file.scala && s.isType() && len(s.params) > 0 &&
			r.arity() > len(s.params) && !strings.HasSuffix(s.params[len(s.params)-1], "*") {
			// A case class extractor's generic field names must not outrank
			// a same-named factory taking a different number of arguments.
			return true
		}
		// A Scala type identifier cannot bind a field or method inherited
		// from another JVM language. Scala objects occupy the term namespace.
		if f.scala && r.name != "" && !r.scalaTerm && (!s.isType() || s.file.scala && s.static) {
			return true
		}
		// A single loaded declaration is not evidence that the overload
		// set is complete. Reject only incompatible literal families.
		if (f.kotlin && s.file.kotlin || f.scala && s.file.scala && s.callable()) && len(r.arguments) <= len(s.params) {
			order, ok := s.order(r.arguments)
			if !ok {
				return true
			}
			for i, a := range r.arguments {
				actual, formal := literalFamily(a.literal), literalFamily(simpleType(s.params[order.at(i)]))
				if f.scala && actual == "" && formal != "" && a.ref != nil && !a.ref.qualified && a.ref.arity() < 0 {
					if local := f.local(a.ref.name, a.ref.span.Start); local != nil {
						actual = literalFamily(local.typ)
					}
				}
				if actual != "" && formal != "" && actual != formal {
					return true
				}
			}
		}
		return false
	})
	if len(candidates) < 2 {
		return candidates
	}
	if f.scala {
		// A final import selector has no expression name or term preference.
		// Keep both namespaces there. Uses, new expressions and qualifiers
		// still select their respective type or term below.
		if r.name == "" && !r.scalaTerm && !slices.ContainsFunc(candidates, func(s *symbol) bool { return !s.file.scala || !s.isType() }) {
			if scalaImportPair(candidates) {
				return candidates
			}
			return nil
		}
		if best := idx.scalaSpecialized(f, r, candidates, depth); best != nil {
			return []*symbol{best}
		}
	}
	if narrowed, ok := idx.javaOverload(f, r, candidates, depth); ok {
		return narrowed
	}
	var types []string
	if r.arity() > 0 && depth < maxDepth {
		for _, a := range r.arguments {
			types = append(types, idx.argType(f, a, depth))
		}
	}
	best := -1
	out := candidates[:0]
	for _, s := range candidates {
		rank := sourceRank(f, s)
		// A Scala class and its companion share the same JVM path.
		if s.file.scala && s.isType() && s.static == r.scalaTerm {
			rank++
		}
		if f.scala && r.scalaTerm && r.arity() >= 0 && s.callable() {
			rank += 3
		}
		if f.scala && s.isType() && !strings.HasPrefix(s.signature, "type ") {
			rank++
		}
		if r.arity() < 0 && (s.isType() || s.kind == field) {
			rank += 3
		}
		order, _ := s.order(r.arguments)
		for i, t := range types {
			if t == "" {
				continue
			}
			j := order.at(i)
			if !f.kotlin && !s.file.scala && s.extension != "" {
				j--
			}
			if j < 0 && t == simpleType(s.extension) || j >= 0 && j < len(s.params) && t == simpleType(s.params[j]) {
				rank += 6
			}
		}
		if rank > best {
			best = rank
			out = out[:0]
		}
		if rank == best {
			out = append(out, s)
		}
	}
	return out
}

func literalFamily(name string) string {
	switch name {
	case "String", "Char", "Boolean":
		return name
	case "Int", "Long", "Short", "Byte", "Float", "Double":
		return "number"
	}
	return ""
}

// Kotlin top-level declarations need not match a file or directory name.
// A literal-call miss can be retried with files containing the callee name.
func (idx *Index) MissingCall(uri string, at Position) string {
	f := idx.files[uri]
	if f != nil && f.kotlin && !f.gradle {
		if r := f.at(at); r != nil && !r.qualified && r.decl == nil && f.imports[r.name] == "" {
			for _, a := range r.arguments {
				if literalFamily(a.literal) != "" {
					return r.name
				}
			}
		}
	}
	return ""
}
