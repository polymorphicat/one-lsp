package lexical

import (
	"maps"
	"strconv"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	ts "github.com/tree-sitter/go-tree-sitter"
)

// While walking a file, keep both field slots when a factory installs
// different functions on the same returned table. Select a slot only for a
// direct call with a proven integer tag. No syntax or guard survives parsing.
type luaFactoryField struct {
	owner       protocol.Range
	arg         int
	guards      []luaGuard
	left, right binding
}

type luaGuard struct {
	op       string
	value    uint64
	negative bool
	source   protocol.Range
}

func luaInteger(text string) (uint64, bool) {
	base := 10
	if strings.HasPrefix(text, "0x") || strings.HasPrefix(text, "0X") {
		base, text = 16, text[2:]
	}
	n, err := strconv.ParseUint(text, base, 53)
	return n, err == nil
}

func (l *luaPass) integer(n *ts.Node, s *scope) (uint64, bool) {
	if n == nil {
		return 0, false
	}
	switch n.Kind() {
	case "number":
		return luaInteger(l.text(n))
	case "identifier":
		t, ok := s.lookup(l.text(n))
		v := l.values[t.span]
		if ok && t.module == "" && !l.reassigned[t.span] && v != nil && v.kind == "integer" {
			return v.integer, true
		}
	}
	return 0, false
}

func (l *luaPass) factoryField(n *ts.Node, s *scope, obj *luaValue, id *ts.Node, v *luaValue) bool {
	if id == nil || obj == nil || obj.table == nil || v == nil || v.kind != "function" || v.anchor == (protocol.Range{}) {
		return false
	}
	key := l.text(id)
	first, ok := obj.table.names[key]
	prev := l.values[first.span]
	if !ok || first.module != "" || l.reassigned[first.span] || prev == nil || prev.kind != "function" || prev == v {
		return false
	}
	branch := l.siblingBranch(n, first.span)
	if branch == nil {
		return false
	}
	f, ok := l.factoryGuards(branch, s, obj)
	f.left = first
	f.right = l.local(&scope{}, id, v, 6)
	obj.table.names[key] = binding{module: ambiguous}
	if !ok {
		return true
	}
	if l.factories == nil {
		l.factories = make(map[*luaValue]map[string]luaFactoryField)
	}
	if l.factories[obj] == nil {
		l.factories[obj] = make(map[string]luaFactoryField)
	}
	l.factories[obj][key] = f
	return true
}

// Read the controlling parameter from the innermost condition. Every outer
// condition up to the factory declaration must guard that same parameter.
func (l *luaPass) factoryGuards(branch *ts.Node, s *scope, obj *luaValue) (luaFactoryField, bool) {
	var result luaFactoryField
	var param protocol.Range
	negative := false
	for depth := 0; depth < 6 && branch != nil; depth++ {
		expr := branch.ChildByFieldName("condition")
		if expr == nil || expr.Kind() != "binary_expression" {
			break
		}
		name, op := expr.ChildByFieldName("left"), expr.ChildByFieldName("operator")
		if name == nil || name.Kind() != "identifier" || op == nil {
			break
		}
		arg, ok := s.lookup(l.text(name))
		if !ok || arg.module != "" || l.reassigned[arg.span] || depth != 0 && param != arg.span {
			break
		}
		param = arg.span
		right := expr.ChildByFieldName("right")
		value, ok := l.integer(right, s)
		if !ok {
			break
		}
		switch l.text(op) {
		case "==", "~=", "<", "<=", ">", ">=":
		default:
			return result, false
		}
		g := luaGuard{op: l.text(op), value: value, negative: negative}
		if right.Kind() == "identifier" {
			t, _ := s.lookup(l.text(right))
			g.source = t.span
		}
		result.guards = append(result.guards, g)
		block := branch.Parent()
		if block == nil || block.Kind() != "block" {
			break
		}
		parent := block.Parent()
		if parent == nil {
			break
		}
		if parent.Kind() == "function_declaration" {
			fn, params := parent.ChildByFieldName("name"), parent.ChildByFieldName("parameters")
			if fn == nil || fn.Kind() != "identifier" || params == nil || !l.span(block).Contains(obj.anchor.Start) {
				break
			}
			result.owner = l.span(fn)
			for j, count := uint(0), params.NamedChildCount(); j < count; j++ {
				id := params.NamedChild(j)
				if id.Kind() != "identifier" {
					break
				}
				if l.span(id) == param {
					result.arg = int(j)
					return result, true
				}
			}
			break
		}
		negative = parent.Kind() == "else_statement"
		if negative {
			parent = parent.Parent()
		}
		yes, no := luaArms(parent)
		if yes == nil || no == nil || !negative && l.span(yes) != l.span(block) {
			break
		}
		branch = parent
	}
	return result, false
}

func (g luaGuard) matches(n uint64) bool {
	switch g.op {
	case "==":
		return n == g.value
	case "~=":
		return n != g.value
	case "<":
		return n < g.value
	case "<=":
		return n <= g.value
	case ">":
		return n > g.value
	default:
		return n >= g.value
	}
}

func (l *luaPass) factoryResult(fn *luaValue, args *ts.Node, s *scope) *luaValue {
	fields := l.factories[fn.result]
	if len(fields) == 0 {
		return fn.result
	}
	view := *fn.result
	view.table = &scope{names: maps.Clone(view.table.names), parent: view.table.parent}
	for key, field := range fields {
		if field.owner != fn.anchor || view.table.names[key].module != ambiguous {
			continue
		}
		var arg *ts.Node
		for i, j, count := uint(0), 0, args.NamedChildCount(); i < count; i++ {
			item := args.NamedChild(i)
			if item.IsExtra() {
				continue
			}
			if j == field.arg {
				arg = item
				break
			}
			j++
		}
		value, ok := l.integer(arg, s)
		if !ok {
			continue
		}
		active := true
		for j, g := range field.guards {
			if l.reassigned[g.source] || j > 0 && g.matches(value) == g.negative {
				active = false
				break
			}
		}
		if !active {
			continue
		}
		target := field.right
		if field.guards[0].matches(value) {
			target = field.left
		}
		view.table.names[key] = target
	}
	return &view
}
