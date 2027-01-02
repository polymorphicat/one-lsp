package lexical

import ts "github.com/tree-sitter/go-tree-sitter"

func (b *rubyScan) parameters(n *ts.Node, s *scope) {
	if n == nil {
		return
	}
	for i, count := uint(0), n.NamedChildCount(); i < count; i++ {
		param := n.NamedChild(i)
		switch param.Kind() {
		case "identifier":
			b.define(param, s, 13, "")
		case "destructured_parameter":
			b.parameters(param, s)
		case "optional_parameter", "keyword_parameter", "splat_parameter", "hash_splat_parameter", "block_parameter":
			b.define(param.ChildByFieldName("name"), s, 13, "")
			b.walk(param.ChildByFieldName("value"), s)
		}
	}
}

func (b *rubyScan) assign(n *ts.Node, s *scope) {
	left, right := n.ChildByFieldName("left"), n.ChildByFieldName("right")
	b.write(left, s)
	instance := b.walk(right, s)
	if left == nil || left.Kind() != "identifier" || n.Kind() != "assignment" || instance == "" || right.Kind() != "call" {
		return
	}
	// A conditional assignment cannot establish the subsequent receiver.
	// A write to a captured outer variable can invalidate an earlier hint.
	switch n.Parent().Kind() {
	case "program", "body_statement", "block_body":
		if local, ok := s.names[b.text(left)]; ok {
			b.instances[local.span] = instance
		}
	}
}

func (b *rubyScan) write(n *ts.Node, s *scope) {
	if n == nil || n.IsMissing() {
		return
	}
	switch n.Kind() {
	case "identifier":
		if t, ok := s.lookup(b.text(n)); ok {
			b.reference(n, t)
			delete(b.instances, t.span)
		} else {
			b.define(n, s, 13, "")
		}
	case "constant", "scope_resolution":
		if !b.inMethod {
			b.constant(n, s, 14)
		}
	case "instance_variable":
		if b.self != "" {
			key := b.self + b.text(n)
			if _, ok := b.exports[key]; ok {
				b.read(n, key)
			} else {
				b.declare(n, key, b.owner, 8)
			}
		}
	case "left_assignment_list", "destructured_left_assignment", "rest_assignment":
		for i, count := uint(0), n.NamedChildCount(); i < count; i++ {
			b.write(n.NamedChild(i), s)
		}
	case "call":
		// obj.value = x calls value=, never the getter value.
		b.walk(n.ChildByFieldName("receiver"), s)
	case "element_reference":
		b.walk(n, s)
	}
}
