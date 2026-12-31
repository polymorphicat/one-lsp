package lexical

import (
	"slices"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	ts "github.com/tree-sitter/go-tree-sitter"
)

// Keep a bounded set of alternative paths for simple branches. A method
// shared by two subclasses can be unambiguous even when the class is not.
func (b *builder) pyChoices(span protocol.Range, paths []pyPath) {
	if len(paths) > 4 {
		return
	}
	for _, path := range paths {
		if path.root == (binding{}) || path.root.module == "" && path.root.name != "" || len(path.steps) > 16 {
			return
		}
	}
	if b.py.choices == nil {
		b.py.choices = make(map[protocol.Range][]pyPath)
	}
	b.py.choices[span] = paths
}

func (b *builder) pyConditional(id, value *ts.Node, s *scope) bool {
	for value != nil && value.Kind() == "parenthesized_expression" && value.NamedChildCount() == 1 {
		value = value.NamedChild(0)
	}
	if value == nil || value.Kind() != "conditional_expression" || value.NamedChildCount() != 3 {
		return false
	}
	b.pyChoices(b.span(id), []pyPath{b.pyPathOf(value.NamedChild(0), s), b.pyPathOf(value.NamedChild(2), s)})
	return true
}

// A guarded update such as "if active: v = v.copy()" has two outcomes.
// Compose the call with each old path without making v depend on itself.
func (b *builder) pyBranchUpdate(n *ts.Node, previous binding, prior []pyPath, next pyPath) {
	if next.root != previous {
		if b.pyAlternative(n, previous) {
			b.pyChoices(previous.span, append(prior, next))
		}
		return
	}
	if len(prior) > 2 || len(next.steps) != 2 || next.steps[0] != "()" {
		return
	}
	stmt := n.Parent()
	if stmt == nil || stmt.Kind() != "expression_statement" {
		return
	}
	block := stmt.Parent()
	if block == nil || block.Kind() != "block" {
		return
	}
	guard := block.Parent()
	if guard == nil || guard.Kind() != "if_statement" || guard.ChildByFieldName("alternative") != nil {
		return
	}
	for _, p := range prior {
		prior = append(prior, pyPath{root: p.root, steps: slices.Concat(next.steps, p.steps)})
	}
	b.pyChoices(previous.span, prior)
}

// Resolve every candidate through the current imports and method resolution
// order. A missing branch or an override defeats the whole inference.
func (q *pyLookup) common(f *file, paths []pyPath, member string) pyDecl {
	var hit pyDecl
	var bound bool
	for i, path := range paths {
		candidate := q.receiver(f, path)
		if member != "" {
			if i != 0 && candidate.instance != bound {
				// The declaration is shared, but a class and an instance
				// disagree about the number of implicit arguments.
				q.dynamic = true
			}
			bound = candidate.instance
			candidate = q.member(candidate, member)
		}
		if candidate.file == nil || hit.file != nil && hit != candidate {
			return pyDecl{}
		}
		hit = candidate
	}
	return hit
}
