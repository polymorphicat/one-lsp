package lexical

import (
	"strings"

	ts "github.com/tree-sitter/go-tree-sitter"
)

// Flow facts live in the parser scope. They never replace the variable's
// declaration, which is still needed for local references and rename.
const phpValue = "\x00phpValue"

func (s *scope) phpRemember(name string, q phpRequest) {
	if name != "" && q.owner != "" && len(q.steps) < phpPathLimit {
		s.put(name+phpValue, binding{name: q.key("")})
	}
}

func (b *builder) phpForget(s *scope, name string) {
	if name == "" {
		return
	}
	if t, ok := s.lookup(name); ok {
		delete(b.php.locals, t.span)
	}
	for ; s != nil; s = s.parent {
		delete(s.names, name+phpValue)
		if _, end := s.names[phpNamespace]; end {
			break
		}
	}
}

// Only variables and simple $this properties have stable identities across
// a condition and its body. Two calls with identical text can return different objects.
func (b *builder) phpSubject(n *ts.Node) string {
	if n == nil {
		return ""
	}
	if n.Kind() == "variable_name" {
		return b.text(n)
	}
	if n.Kind() == "member_access_expression" && b.text(n.ChildByFieldName("object")) == "$this" {
		if id := n.ChildByFieldName("name"); id != nil && id.Kind() == "name" {
			return "$this->" + b.text(id)
		}
	}
	return ""
}

// Narrow only the positive branch. With && only the final operand is known
// to have been evaluated without a later expression mutating the variable.
func (b *builder) phpCondition(cond *ts.Node) *ts.Node {
	for cond != nil {
		switch cond.Kind() {
		case "parenthesized_expression":
			cond = cond.NamedChild(0)
		case "binary_expression":
			switch strings.ToLower(b.text(cond.ChildByFieldName("operator"))) {
			case "&&", "and":
				cond = cond.ChildByFieldName("right")
			case "instanceof":
				return cond
			default:
				return nil
			}
		default:
			return nil
		}
	}
	return nil
}

func (b *builder) phpGuard(n *ts.Node, s *scope, prefix string) bool {
	cond := b.phpCondition(n.ChildByFieldName("condition"))
	body := n.ChildByFieldName("body")
	if cond == nil || body == nil {
		return false
	}
	name := b.phpSubject(cond.ChildByFieldName("left"))
	typ := cond.ChildByFieldName("right")
	if name == "" || typ == nil || (typ.Kind() != "name" && typ.Kind() != "qualified_name") {
		return false
	}
	if strings.HasPrefix(name, "$this->") {
		if _, ok := s.lookup("$this"); !ok {
			return false
		}
	}
	owner := b.phpReceiver(typ, s, prefix, true)
	if owner.owner == "" {
		return false
	}
	owner.static = false
	inner := &scope{parent: s}
	inner.phpRemember(name, owner)
	for i := uint(0); i < n.NamedChildCount(); i++ {
		c := n.NamedChild(i)
		target := s
		if c.Id() == body.Id() {
			target = inner
		}
		b.namespaced(c, target, prefix)
	}
	return true
}

func (b *builder) phpForeach(n *ts.Node, s *scope, prefix string) bool {
	body := n.ChildByFieldName("body")
	if body == nil || n.NamedChildCount() < 3 {
		return false
	}
	source, target := n.NamedChild(0), n.NamedChild(1)
	if source.IsExtra() || target.IsExtra() {
		return false
	}
	inner := &scope{parent: s}
	b.namespaced(source, s, prefix)
	items := b.phpReceiver(source, s, prefix, false)
	bind := func(id *ts.Node) {
		if id != nil && id.Kind() == "variable_name" {
			b.phpForget(s, b.text(id))
			b.define(id, inner, 13, "")
		}
	}
	if target.Kind() == "pair" {
		bind(target.NamedChild(0))
		target = target.NamedChild(1)
	}
	if target != nil && target.Kind() == "by_ref" {
		target = target.NamedChild(0)
	}
	bind(target)
	if target != nil && target.Kind() == "variable_name" {
		items.steps = append([]phpStep{{kind: phpElement}}, items.steps...)
		inner.phpRemember(b.text(target), items)
	}
	b.namespaced(body, inner, prefix)
	return true
}

func (b *builder) phpClosure(n *ts.Node, s *scope, prefix string) {
	inner := &scope{parent: s}
	ns, _ := s.lookup(phpNamespace)
	inner.put(phpNamespace, ns)
	capture := func(name string) {
		if target, ok := s.lookup(name); ok {
			inner.put(name, target)
		}
		if val, ok := s.lookup(name + phpValue); ok {
			inner.put(name+phpValue, val)
		}
	}
	if n.ChildByFieldName("static_modifier") == nil {
		capture("$this")
	}
	if n.Kind() == "arrow_function" {
		for outer := s; outer != nil; outer = outer.parent {
			for name, t := range outer.names {
				if !strings.HasPrefix(name, "$") || name == "$this" || strings.HasPrefix(name, "$this->") {
					continue
				}
				if _, exists := inner.names[name]; !exists {
					inner.put(name, t)
				}
			}
			if _, end := outer.names[phpNamespace]; end {
				break
			}
		}
	}
	for i := uint(0); i < n.NamedChildCount(); i++ {
		c := n.NamedChild(i)
		switch c.Kind() {
		case "anonymous_function_use_clause":
			for j := uint(0); j < c.NamedChildCount(); j++ {
				v := c.NamedChild(j)
				if v.Kind() == "variable_name" {
					capture(b.text(v))
				}
				b.namespaced(v, s, prefix)
			}
		case "formal_parameters":
			for j := uint(0); j < c.NamedChildCount(); j++ {
				p := c.NamedChild(j)
				name := p.ChildByFieldName("name")
				if name != nil {
					delete(inner.names, b.text(name)+phpValue)
					b.phpLocal(name, phpClass(b.text(p.ChildByFieldName("type")), s, ns.name))
				}
			}
			b.namespaced(c, inner, prefix)
		default:
			b.namespaced(c, inner, prefix)
		}
	}
}
