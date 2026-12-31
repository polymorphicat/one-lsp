package jvm

import (
	"slices"
	"strings"
)

// Resolve a member's declared type where it was written. A trait may
// inherit its nested types and aliases, and a nested class can see types
// in an enclosing trait. Alias targets use the alias's own imports.
func (idx *Index) scalaReceiverType(s *symbol, depth int) string {
	for ; depth <= maxDepth; depth++ {
		f, name := s.file, s.typ
		if name == "" {
			return ""
		}
		var path string
		if !strings.Contains(name, ".") {
			if param := f.local(name, s.selection.Start); param != nil && param.isType() {
				if param.typ == "" || s == param {
					return ""
				}
				s = param
				continue
			}
			for owner := s.owner; owner != "" && owner != f.pkg; owner, _ = split(owner) {
				for _, t := range idx.member(f, owner, name, -1, map[string]bool{}) {
					if !t.isType() || t.static || !visible(f, t) {
						continue
					}
					if path != "" && path != t.path() {
						return ""
					}
					path = t.path()
				}
				if path != "" {
					break
				}
			}
		}
		if path == "" {
			path = idx.typePath(f, name, false)
		}
		if prefix, field, ok := strings.Cut(name, "."); ok && path == "" && !strings.Contains(field, ".") {
			// A type alias may refer to a stable member path (type Elem = input.Part).
			site := &importSite{name: s.selection, scoped: &scalaImportScope{owner: s.owner}}
			if v, found := idx.scalaImportValue(f, site, prefix); found && v != nil {
				receiver := idx.scalaImportReceiver(f, site, v, depth+1)
				if receiver == "" {
					return ""
				}
				members := idx.scalaMember(f, receiver, field, -1, false, map[string]bool{})
				if len(members) == 1 && members[0].isType() && !members[0].static && visible(f, members[0]) {
					path = members[0].path()
				}
			}
		}
		if path == "" {
			return ""
		}
		pkg, local := split(path)
		var alias *symbol
		for _, t := range idx.sourceGroup(f, pkg, local) {
			if t.file.scala && t.isType() && !t.static && t.typ != "" {
				if alias != nil {
					return ""
				}
				alias = t
			}
		}
		if alias == nil {
			return path
		}
		s = alias
	}
	return ""
}

// A class and its companion have the same JVM path. Resolve only the
// owner on the selected side, even if the other side has no companion.
// A known path with no unique owner must never fall back to both sides.
func (idx *Index) scalaOwner(f *file, owner string, object bool) (*symbol, bool) {
	var match *symbol
	known := false
	for _, t := range idx.lookup(f, owner, -1) {
		if !t.file.scala || !t.isType() {
			continue
		}
		known = true
		if t.static != object && !(object && strings.HasPrefix(t.signature, "enum ")) {
			continue
		}
		if match != nil {
			return nil, true
		}
		match = t
	}
	return match, known
}

func (idx *Index) scalaInsideObject(f *file, owner string, at Position) bool {
	pkg, name := split(owner)
	for _, s := range idx.members[pkg][name] {
		if s.file.uri == f.uri && s.static && s.isType() && s.extent.Contains(at) {
			return true
		}
	}
	return false
}

func (s *symbol) containsMember(member *symbol, object bool) bool {
	// Enum cases are values of the companion, not instance members.
	if strings.HasPrefix(s.signature, "enum ") && member.static != object {
		return false
	}
	return member.file == s.file && s.extent.Contains(member.selection.Start)
}

func (idx *Index) scalaMember(f *file, owner, name string, args int, object bool, seen map[string]bool) []*symbol {
	if seen[owner] {
		return nil
	}
	t, known := idx.scalaOwner(f, owner, object)
	if !known {
		return idx.member(f, owner, name, args, seen)
	}
	if t == nil {
		return nil
	}
	seen[owner] = true
	var out []*symbol
	for _, s := range idx.lookup(f, join(owner, name), args) {
		if t.containsMember(s, object) {
			out = append(out, s)
		}
	}
	if len(out) > 0 {
		return out
	}
	complete := true
	for _, base := range t.bases {
		paths := idx.paths(t.file, base)
		if len(paths) != 1 {
			complete = false
			continue
		}
		out = append(out, idx.scalaMember(f, paths[0], name, args, false, seen)...)
	}
	// An unresolved mixin may supply the missing concrete implementation
	// of another base's abstract type. Do not present that abstract slot
	// as a substitute for a deleted concrete declaration.
	if !complete {
		out = slices.DeleteFunc(out, func(s *symbol) bool {
			return s.isType() && s.typ == "" && strings.HasPrefix(s.signature, "type ")
		})
	}
	return out
}

func (c *completionList) scalaQualified(owner string, object bool) {
	if c.visited[owner] {
		return
	}
	target, known := c.idx.scalaOwner(c.from, owner, object)
	if !known {
		c.members(owner, object)
		return
	}
	if target == nil {
		return
	}
	c.visited[owner] = true
	for name, group := range c.idx.members[owner] {
		for _, s := range group {
			if target.containsMember(s, object) {
				c.add(name, s)
			}
		}
	}
	for _, base := range target.bases {
		for _, path := range c.idx.paths(target.file, base) {
			c.scalaQualified(path, false)
		}
	}
}

// Nested Scala classes can see unqualified declarations from enclosing
// types. An explicit receiver cannot fall through to a lexical scope.
func (idx *Index) scalaLookup(f *file, r *reference, owner string, object bool) []*symbol {
	for depth := 0; depth < maxDepth; depth++ {
		if !r.qualified {
			object = idx.scalaInsideObject(f, owner, r.span.Start)
		}
		direct := idx.scalaMember(f, owner, r.name, r.arity(), object, map[string]bool{})
		if len(direct) > 0 || r.qualified {
			return direct
		}
		owner, _ = split(owner)
		if owner == "" || owner == f.pkg {
			return nil
		}
	}
	return nil
}

// Calling a stable value or this selects apply. Its result, not the
// callable itself, is the receiver in value(a).method or this(a) op b.
func (idx *Index) scalaApplyResult(f *file, owner string, object bool, r *reference, depth int) string {
	target := idx.scalaApply(f, owner, object, r, depth)
	if target == nil {
		return ""
	}
	return idx.scalaReceiverType(target, depth+1)
}

func (idx *Index) scalaApply(f *file, owner string, object bool, r *reference, depth int) *symbol {
	if owner == "" || depth >= maxDepth {
		return nil
	}
	apply := *r
	apply.name, apply.scalaTerm = "apply", true
	members := idx.scalaMember(f, owner, apply.name, apply.arity(), object, map[string]bool{})
	targets := idx.selectTargets(f, &apply, members, depth+1)
	if len(targets) == 1 && targets[0].callable() {
		return targets[0]
	}
	return nil
}
