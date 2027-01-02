package lexical

import (
	"iter"
	"slices"
	"strings"

	ts "github.com/tree-sitter/go-tree-sitter"
)

type swiftScan struct {
	*builder
	members *scope
	owner   string
}

func (b *builder) scanSwift(root *ts.Node) {
	swiftScan{builder: b}.block(root, b.top, "")
}

func swiftChild(n *ts.Node, kind string) *ts.Node {
	if n != nil {
		for i, count := uint(0), n.NamedChildCount(); i < count; i++ {
			if child := n.NamedChild(i); child.Kind() == kind {
				return child
			}
		}
	}
	return nil
}

// A module import grants access to public names in that target. A selective
// import only makes the requested declaration visible in this file.
func (b swiftScan) addImport(n *ts.Node) {
	id := swiftChild(n, "identifier")
	if id == nil || n.HasError() {
		return
	}
	switch id.NamedChildCount() {
	case 1:
		b.spaces = append(b.spaces, b.text(id.NamedChild(0)))
	case 2:
		if prev := id.PrevSibling(); prev != nil && prev.Kind() == "func" {
			member := id.NamedChild(1)
			name := b.text(id.NamedChild(0)) + "." + b.text(member)
			b.spaces = append(b.spaces, name)
			b.reference(member, binding{module: qualified, name: name})
		}
	}
}

func (b swiftScan) declare(n, id *ts.Node, s *scope, owner string, kind int) {
	if id == nil || id.IsMissing() || (id.Kind() != "simple_identifier" && id.Kind() != "type_identifier") {
		return
	}
	name := b.text(id)
	if name == "_" || name == "" {
		return
	}
	var export string
	if s == b.top {
		switch b.text(swiftChild(swiftChild(n, "modifiers"), "visibility_modifier")) {
		case "private", "fileprivate":
		case "public", "open":
			export = name
		default:
			export = swiftInternal + name
		}
	}
	_, duplicate := s.names[name]
	b.define(id, s, kind, export)
	if owner != "" {
		b.addMember(owner, symbol{name, kind, b.span(id)})
	}
	if duplicate {
		// Swift overloads need argument and result types. Keep each
		// declaration's own location but never choose one by scan order.
		s.put(name, binding{module: ambiguous})
	} else if s == b.top && kind == 12 {
		// A sibling can add an overload even when a declaration is in
		// this file. Keep the declaration local, defer its uses.
		s.put(name, binding{module: qualified, name: name})
	}
}

// Build settings are unavailable. An import or declaration inside a
// conditional compilation region cannot authorize an unconditional jump.
func (b swiftScan) unconditional(n *ts.Node) iter.Seq[*ts.Node] {
	return func(yield func(*ts.Node) bool) {
		depth := 0
		for i, count := uint(0), n.NamedChildCount(); i < count; i++ {
			child := n.NamedChild(i)
			if child.Kind() == "directive" {
				switch text := b.text(child); {
				case strings.HasPrefix(text, "#if"):
					depth++
				case strings.HasPrefix(text, "#endif") && depth > 0:
					depth--
				}
				continue
			}
			if depth == 0 && !yield(child) {
				return
			}
		}
	}
}

// Functions and type members are visible throughout their containing scope.
// Local initializers, including "let x = x", see the preceding environment.
func (b swiftScan) block(n *ts.Node, s *scope, owner string) {
	if n == nil {
		return
	}
	local := n.Kind() == "statements"
	for child := range b.unconditional(n) {
		switch child.Kind() {
		case "import_declaration":
			if s == b.top {
				b.addImport(child)
			}
		case "function_declaration":
			if child.ChildByFieldName("body") == nil {
				continue
			}
			kind := 12
			if owner != "" {
				kind = 6
			}
			b.declare(child, child.ChildByFieldName("name"), s, owner, kind)
		case "typealias_declaration":
			b.declare(child, child.ChildByFieldName("name"), s, owner, 26)
		case "class_declaration", "protocol_declaration":
			kind := 5
			switch b.text(child.ChildByFieldName("declaration_kind")) {
			case "struct":
				kind = 23
			case "enum":
				kind = 10
			case "protocol":
				kind = 11
			case "extension":
				continue
			}
			b.declare(child, child.ChildByFieldName("name"), s, owner, kind)
		case "property_declaration":
			if !local {
				b.properties(child, s, owner, true)
			}
		}
	}
	for child := range b.unconditional(n) {
		switch child.Kind() {
		case "property_declaration":
			s = b.properties(child, s, owner, false)
		case "guard_statement":
			s = b.conditions(child, s)
		default:
			b.walk(child, s)
		}
	}
}

func (b swiftScan) pattern(n, pattern *ts.Node, s *scope, owner string, kind int) {
	if id := pattern.ChildByFieldName("bound_identifier"); id != nil {
		b.declare(n, id, s, owner, kind)
		return
	}
	// Tuple patterns wrap each element in another pattern. Their leaves
	// have no bound_identifier field in this grammar.
	for i, count := uint(0), pattern.NamedChildCount(); i < count; i++ {
		child := pattern.NamedChild(i)
		if child.Kind() == "pattern" {
			b.pattern(n, child, s, owner, kind)
		} else if pattern.ChildCount() == 1 && child.Kind() == "simple_identifier" {
			b.declare(n, child, s, owner, kind)
		}
	}
}

// A branch may match an existing value. Only let and var introduce
// bindings, either around an entire pattern or inside a nested one.
func (b swiftScan) branchBindings(n *ts.Node, s *scope) {
	for i, count := uint(0), n.NamedChildCount(); i < count; i++ {
		child := n.NamedChild(i)
		if child.Kind() != "switch_pattern" && child.Kind() != "pattern" {
			continue
		}
		if swiftChild(child, "value_binding_pattern") != nil {
			b.pattern(n, child, s, "", 13)
		} else {
			b.branchBindings(child, s)
		}
	}
}

func (b swiftScan) properties(n *ts.Node, s *scope, owner string, predeclare bool) *scope {
	kind := 13
	if owner != "" {
		kind = 7
	} else if b.text(swiftChild(n, "value_binding_pattern")) == "let" {
		kind = 14
	}
	local := owner == "" && s != b.top
	var pattern *ts.Node
	commit := func() {
		if pattern != nil && (predeclare || local) {
			if local {
				s = &scope{parent: s}
			}
			b.pattern(n, pattern, s, owner, kind)
		}
	}
	for i, count := uint(0), n.NamedChildCount(); i < count; i++ {
		child := n.NamedChild(i)
		if child.Kind() == "pattern" {
			commit()
			pattern = child
		} else if !predeclare {
			switch child.Kind() {
			case "type_annotation":
				if pattern != nil {
					b.annotation(swiftChild(child, "user_type"), pattern.ChildByFieldName("bound_identifier"), s)
				}
			case "modifiers", "value_binding_pattern", "willset_didset_block":
			default:
				b.walk(child, s)
			}
		}
	}
	commit()
	return s
}

// Keep a type use as an ordinary reference. Its target span records the
// declaration carrying the explicit annotation for typeDefinition queries.
func (b swiftScan) annotation(typ, id *ts.Node, s *scope) {
	if typ == nil || typ.NamedChildCount() == 0 || typ.NamedChildCount() > 2 {
		return
	}
	token := typ.NamedChild(typ.NamedChildCount() - 1)
	if token.Kind() != "type_identifier" {
		return
	}
	name := b.text(token)
	if typ.NamedChildCount() == 2 {
		module := b.text(typ.NamedChild(0))
		if _, local := s.lookup(module); local || !slices.Contains(b.spaces, module) {
			return
		}
		name = module + "." + name
	} else if generic, ok := s.lookup(swiftType + name); ok {
		b.reference(token, generic)
		return
	}
	to := binding{module: qualified, name: swiftType + name}
	if id != nil {
		to.span = b.span(id)
	}
	b.reference(token, to)
}

func (b swiftScan) generics(n *ts.Node, s *scope) {
	if params := swiftChild(n, "type_parameters"); params != nil {
		for i := uint(0); i < params.NamedChildCount(); i++ {
			id := swiftChild(params.NamedChild(i), "type_identifier")
			if id != nil && !id.IsMissing() {
				b.defineKey(id, s, 26, swiftType+b.text(id), "")
			}
		}
	}
}

func (b swiftScan) parameter(n *ts.Node, s *scope) {
	id := n.ChildByFieldName("name")
	b.annotation(swiftChild(n, "user_type"), id, s)
	b.declare(n, id, s, "", 13)
}

func (b swiftScan) function(n *ts.Node, s *scope) {
	inner := &scope{parent: s}
	b.generics(n, inner)
	for i, count := uint(0), n.NamedChildCount(); i < count; i++ {
		child := n.NamedChild(i)
		switch child.Kind() {
		case "parameter":
			b.parameter(child, inner)
		case "user_type":
			b.annotation(child, n.ChildByFieldName("name"), inner)
		case "function_body", "statements":
			b.walk(child, inner)
		case "lambda_function_type":
			if params := swiftChild(child, "lambda_function_type_parameters"); params != nil {
				for j := uint(0); j < params.NamedChildCount(); j++ {
					b.parameter(params.NamedChild(j), inner)
				}
			}
		case "capture_list":
			for j := uint(0); j < child.NamedChildCount(); j++ {
				item := child.NamedChild(j)
				id := item.ChildByFieldName("name")
				if value := item.ChildByFieldName("value"); value != nil {
					b.walk(value, s)
					b.declare(item, id, inner, "", 13)
				} else {
					b.walk(id, s)
				}
			}
		default:
			if n.FieldNameForNamedChild(uint32(i)) == "default_value" {
				b.walk(child, s)
			}
		}
	}
}

// Optional bindings become visible after their initializer. A guard keeps
// the success scope for following statements, never for its else block.
func (b swiftScan) conditions(n *ts.Node, outer *scope) *scope {
	active := outer
	var pending *ts.Node
	for i, count := uint(0), n.ChildCount(); i < count; i++ {
		child := n.Child(i)
		switch child.Kind() {
		case ",", "{", "else":
			if pending != nil {
				active = &scope{parent: active}
				b.declare(n, pending, active, "", 13)
				pending = nil
			}
			if child.Kind() == "else" {
				for j := i + 1; j < count; j++ {
					b.walk(n.Child(j), outer)
				}
				return active
			}
		case "case", "pattern":
			return outer
		default:
			if n.FieldNameForChild(uint32(i)) == "bound_identifier" {
				pending = child
			} else if child.IsNamed() {
				b.walk(child, active)
			}
		}
	}
	return active
}

// The grammar can parse a + b * Ink.tint as a navigation suffix on
// (a + b * Ink). Its receiver is Ink. Visit each left operand exactly
// once and never unwrap an explicit tuple, call or parenthesized value.
func (b swiftScan) navigationReceiver(n *ts.Node, s *scope) *ts.Node {
	for n != nil && (n.Kind() == "additive_expression" || n.Kind() == "multiplicative_expression") {
		lhs, rhs := n.ChildByFieldName("lhs"), n.ChildByFieldName("rhs")
		if lhs == nil || rhs == nil || rhs.EndByte() != n.EndByte() || n.HasError() {
			break
		}
		b.walk(lhs, s)
		n = rhs
	}
	return n
}

func (b swiftScan) walk(n *ts.Node, s *scope) {
	if n == nil || n.IsMissing() || n.IsError() {
		return
	}
	switch n.Kind() {
	case "import_declaration", "attribute", "modifiers", "directive", "value_argument_label", "navigation_suffix",
		"pattern", "typealias_declaration", "type_parameters", "user_type",
		"enum_entry", "protocol_function_declaration", "protocol_property_declaration", "subscript_declaration":
		return
	case "switch_entry", "catch_block":
		inner := &scope{parent: s}
		if n.Kind() == "catch_block" && n.ChildByFieldName("error") == nil {
			inner.put("error", binding{module: ambiguous})
		}
		b.branchBindings(n, inner)
		b.walk(swiftChild(n, "statements"), inner)
		return
	case "class_declaration", "protocol_declaration":
		b.members = &scope{parent: s}
		b.owner = b.text(n.ChildByFieldName("name"))
		b.exports[swiftOwner+b.owner] = binding{module: ambiguous}
		b.generics(n, b.members)
		b.block(n.ChildByFieldName("body"), b.members, b.owner)
		return
	case "function_declaration", "init_declaration", "lambda_literal":
		b.function(n, s)
		return
	case "statements":
		b.block(n, &scope{parent: s}, "")
		return
	case "if_statement", "while_statement":
		b.conditions(n, s)
		return
	case "for_statement":
		b.walk(n.ChildByFieldName("collection"), s)
		item := n.ChildByFieldName("item")
		if item != nil {
			loop := &scope{parent: s}
			b.pattern(n, item, loop, "", 13)
			b.walk(swiftChild(n, "where_clause"), loop)
			b.walk(swiftChild(n, "statements"), loop)
		}
		return
	case "navigation_expression":
		target, suffix := n.ChildByFieldName("target"), n.ChildByFieldName("suffix")
		id := swiftChild(suffix, "simple_identifier")
		if id != nil {
			target = b.navigationReceiver(target, s)
		}
		if target != nil && id != nil {
			switch target.Kind() {
			case "self_expression":
				if b.members != nil {
					if b.completionAt(id) {
						b.selfCompletion(id)
					}
					if member, ok := b.members.names[b.text(id)]; ok {
						b.reference(id, member)
					}
				}
				return
			case "simple_identifier":
				module := b.text(target)
				if _, local := s.lookup(module); !local && slices.Contains(b.spaces, module) {
					b.reference(id, binding{module: qualified, name: module + "." + b.text(id)})
					return
				}
			}
		}
		b.walk(target, s)
		return
	case "simple_identifier":
		name := b.text(n)
		if name == "_" || strings.HasPrefix(name, "$") {
			return
		}
		target, ok := s.lookup(name)
		if b.members != nil && (!ok || target.module == qualified) && n.Parent().Kind() == "call_expression" {
			b.reference(n, binding{module: qualified, name: swiftOwner + b.owner + "." + name})
			if ok {
				return
			}
		}
		b.use(n, s, name, "")
		if !ok && b.members == nil {
			b.reference(n, binding{module: qualified, name: name})
		}
		return
	}
	for i, count := uint(0), n.NamedChildCount(); i < count; i++ {
		child := n.NamedChild(i)
		if n.Kind() == "tuple_expression" && n.FieldNameForNamedChild(uint32(i)) == "name" ||
			n.Kind() == "prefix_expression" && b.text(n.Child(0)) == "." {
			continue
		}
		b.walk(child, s)
	}
}

// A self selector can only see members of this type. Inspect the immediate
// body at the completion cursor so ordinary indexing needs no receiver map.
func (b swiftScan) selfCompletion(id *ts.Node) {
	for child := id; child != nil; child = child.Parent() {
		body := child.Parent()
		if body == nil || body.Kind() != "class_body" {
			continue
		}
		static := b.typeMember(child)
		visible := &scope{}
		for member := range b.unconditional(body) {
			if member.HasError() || b.typeMember(member) != static {
				continue
			}
			switch member.Kind() {
			case "function_declaration":
				if name := member.ChildByFieldName("name"); name != nil && member.ChildByFieldName("body") != nil {
					visible.put(b.text(name), binding{name: "method"})
				}
			case "property_declaration":
				for i := uint(0); i < member.NamedChildCount(); i++ {
					pattern := member.NamedChild(i)
					if pattern.Kind() == "pattern" {
						if name := pattern.ChildByFieldName("bound_identifier"); name != nil {
							visible.put(b.text(name), binding{})
						}
					}
				}
			}
		}
		b.use(id, visible, "self", "")
		return
	}
}

func (b swiftScan) typeMember(decl *ts.Node) bool {
	for i := uint(0); i < decl.ChildCount(); i++ {
		switch child := decl.Child(i); child.Kind() {
		case "class":
			return true
		case "modifiers":
			for j := uint(0); j < child.NamedChildCount(); j++ {
				if b.text(child.NamedChild(j)) == "static" {
					return true
				}
			}
		}
	}
	return false
}
