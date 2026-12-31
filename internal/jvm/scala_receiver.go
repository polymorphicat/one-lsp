package jvm

import "strings"

// Resolve a member's declared type where it was written. A trait may
// inherit its nested types and aliases, and a nested class can see types
// in an enclosing trait. Alias targets use the alias's own imports.
func (idx *Index) scalaReceiverType(s *symbol, depth int) string {
	for ; depth <= maxDepth; depth++ {
		f, name := s.file, s.typ
		var path string
		if !strings.Contains(name, ".") {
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

// A class and its companion object share the same index path, but expose
// different members and may extend different traits. Use declaration
// ranges from the indexed file to separate the two without a new index.
func (c *completionList) scalaQualified(owner string, object bool) {
	if c.visited[owner] {
		return
	}
	var cls, companion *symbol
	for _, t := range c.idx.lookup(c.from, owner, -1) {
		if !t.file.scala || !t.isType() {
			continue
		}
		if t.static {
			companion = t
		} else {
			cls = t
		}
	}
	if cls == nil || companion == nil || cls.file != companion.file {
		c.members(owner, object)
		return
	}
	c.visited[owner] = true
	target := cls
	if object {
		target = companion
	}
	for name, group := range c.idx.members[owner] {
		for _, s := range group {
			if s.file == target.file && target.extent.Contains(s.selection.Start) {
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
