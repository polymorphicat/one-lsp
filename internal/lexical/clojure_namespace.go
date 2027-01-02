package lexical

import ts "github.com/tree-sitter/go-tree-sitter"

// Store exact ns/var keys in the root-bounded qualified index. No classpath
// search, filename convention or implicit global var lookup is involved.
func (c *clojureScan) namespace(forms []*ts.Node) {
	id := clojureID(forms[0])
	c.ns = c.text(id)
	c.spaces = []string{""}
	c.defineKey(id, c.top, 3, "\x00ns", c.ns)
	c.qualifiers.put(c.ns, binding{name: c.ns, span: c.span(id)})
	// A platform-specific libspec can also introduce or replace an alias
	// used by an unconditional spec. Do not choose a reader feature set.
	for _, clause := range forms[1:] {
		if clojureConditional(clause) {
			return
		}
	}
	for _, clause := range forms[1:] {
		if clause.Kind() != "list_lit" {
			continue
		}
		parts := clojureForms(clause)
		if len(parts) == 0 || c.text(parts[0]) != ":require" {
			continue
		}
		for _, spec := range parts[1:] {
			c.require(spec)
		}
	}
}

func clojureConditional(n *ts.Node) bool {
	switch n.Kind() {
	case "read_cond_lit", "splicing_read_cond_lit":
		return true
	case "list_lit", "vec_lit":
		for i, size := uint(0), n.NamedChildCount(); i < size; i++ {
			if clojureConditional(n.NamedChild(i)) {
				return true
			}
		}
	}
	return false
}

// Accept only literal libspecs, including [lib :as alias :refer [a b]].
// Validate all options before recording a binding. A trailing :rename, for
// example, changes which unqualified symbols are actually in scope.
func (c *clojureScan) require(spec *ts.Node) {
	parts := []*ts.Node{spec}
	if spec.Kind() == "vec_lit" {
		parts = clojureForms(spec)
	}
	if len(parts)%2 == 0 {
		return
	}
	id := clojureID(parts[0])
	if id == nil {
		return
	}
	var alias *ts.Node
	var names []*ts.Node
	for i := 1; i < len(parts); i += 2 {
		value := parts[i+1]
		switch c.text(parts[i]) {
		case ":as":
			if alias != nil || clojureID(value) == nil {
				return
			}
			alias = clojureID(value)
		case ":refer":
			if names != nil || value.Kind() != "vec_lit" {
				return
			}
			names = clojureForms(value)
			for _, item := range names {
				if clojureID(item) == nil {
					return
				}
			}
		default:
			return
		}
	}

	ns := c.text(id)
	c.importName(id, &c.qualifiers, binding{module: qualified, name: ns})
	if alias != nil {
		c.importName(alias, &c.qualifiers, binding{span: c.span(alias), name: ns})
	}
	for _, item := range names {
		name := clojureID(item)
		c.importName(name, c.top, binding{module: qualified, name: ns + "/" + c.text(name)})
	}
}

func (c *clojureScan) importName(id *ts.Node, s *scope, target binding) {
	key := c.text(id)
	if previous, ok := s.lookup(key); ok && previous != target {
		target = binding{module: ambiguous}
	}
	c.declareBinding(s, key, c.span(id), target)
	if c.pyCursor == nil {
		c.use(id, s, key, "")
	}
}

func (c *clojureScan) symbol(n *ts.Node, s *scope) {
	id := n.ChildByFieldName("name")
	name := c.text(id)
	prefix := n.ChildByFieldName("namespace")
	if c.pyCursor != nil {
		if prefix != nil {
			if c.text(prefix) != c.ns {
				return
			}
			s = c.top
		}
		if c.completionAt(id) {
			c.use(id, visibleNames(s), name, "")
		}
		return
	}
	if prefix == nil {
		// Retain an unresolved cursor's scope for completion, without
		// letting a later defn retroactively bind an earlier use.
		if _, ok := s.lookup(name); !ok {
			name = ""
		}
		c.use(id, s, name, "")
		return
	}
	owner, ok := c.qualifiers.lookup(c.text(prefix))
	if !ok || owner.module == ambiguous {
		return
	}
	c.reference(prefix, owner)
	if owner.name == c.ns {
		if target, ok := c.top.lookup(name); ok && target.module == "" {
			c.use(id, c.top, name, "")
		}
		return
	}
	c.reference(id, binding{module: qualified, name: owner.name + "/" + name})
}
