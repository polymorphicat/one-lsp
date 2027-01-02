package lexical

import (
	"strconv"
	"strings"

	ts "github.com/tree-sitter/go-tree-sitter"
)

// All variables in a pattern become visible together. A repeated variable
// matches its first occurrence, while ^x still refers to the preceding x.
func (e elixirScanner) bindPattern(nodes ...*ts.Node) {
	var fresh scope
	for _, n := range nodes {
		e.pattern(n, &fresh)
	}
	for name, target := range fresh.names {
		e.declareBinding(e.vars, name, target.span, target)
	}
}

func (e elixirScanner) pattern(n *ts.Node, fresh *scope) {
	if n == nil || n.IsMissing() || n.IsError() {
		return
	}
	switch n.Kind() {
	case "identifier":
		name := e.text(n)
		if name == "_" {
			return
		}
		target, ok := fresh.names[name]
		if !ok {
			target = binding{span: e.span(n)}
			fresh.put(name, target)
		}
		e.reference(n, target)
	case "unary_operator":
		if e.operator(n) == "^" {
			e.read(n.ChildByFieldName("operand"))
		}
	case "binary_operator":
		switch e.operator(n) {
		case "=", "|", "<>":
			e.pattern(n.ChildByFieldName("left"), fresh)
			e.pattern(n.ChildByFieldName("right"), fresh)
		case "::":
			e.pattern(n.ChildByFieldName("left"), fresh)
		case "=>":
			e.expr(n.ChildByFieldName("left"))
			e.pattern(n.ChildByFieldName("right"), fresh)
		}
	case "pair":
		e.pattern(n.ChildByFieldName("value"), fresh)
	case "struct":
		for part := range elixirChildren(n) {
			if part.Kind() == "identifier" && e.text(part) != "__MODULE__" {
				e.pattern(part, fresh)
			} else {
				e.moduleRef(part)
			}
		}
	case "arguments", "block", "tuple", "list", "keywords", "map", "map_content", "bitstring":
		for item := range elixirChildren(n) {
			e.pattern(item, fresh)
		}
	}
}

func (e elixirScanner) read(n *ts.Node) bool {
	if n == nil || n.Kind() != "identifier" {
		return false
	}
	if t, ok := e.vars.lookup(e.text(n)); ok {
		e.completion(n, "")
		e.reference(n, t)
		return true
	}
	return false
}

func (e elixirScanner) expr(n *ts.Node) {
	if n == nil || n.IsMissing() || n.IsError() {
		return
	}
	switch n.Kind() {
	case "identifier":
		if e.text(n) == "__MODULE__" {
			e.moduleRef(n)
		} else if !e.read(n) {
			e.invoke(n, 0)
		}
	case "alias", "dot":
		e.moduleRef(n)
	case "call":
		e.call(n, 0)
	case "binary_operator":
		left, right := n.ChildByFieldName("left"), n.ChildByFieldName("right")
		switch e.operator(n) {
		case "=", "<-":
			e.expr(right)
			pattern, guard := e.splitGuard(left)
			e.bindPattern(pattern)
			e.expr(guard)
		case "|>":
			e.expr(left)
			if right != nil && right.Kind() == "call" {
				e.call(right, 1)
			} else if right != nil && right.Kind() == "identifier" {
				e.invoke(right, 1)
			}
		case "::":
			e.expr(left)
		case "and", "or", "&&", "||":
			e.expr(left)
			e.child().expr(right)
		default:
			e.expr(left)
			e.expr(right)
		}
	case "unary_operator":
		op := n.ChildByFieldName("operand")
		switch e.operator(n) {
		case "@":
			// Attributes include type specifications, not ordinary calls.
			return
		case "&":
			if e.operator(op) == "/" {
				e.capture(op)
			} else {
				e.child().expr(op)
			}
		default:
			e.expr(op)
		}
	case "stab_clause":
		e.clause(n, true)
	case "do_block":
		e.block(n, "")
	case "pair":
		e.expr(n.ChildByFieldName("value"))
	default:
		for child := range elixirChildren(n) {
			e.expr(child)
		}
	}
}

func (e elixirScanner) capture(n *ts.Node) {
	name, size := n.ChildByFieldName("left"), n.ChildByFieldName("right")
	if name == nil || size == nil || size.Kind() != "integer" {
		return
	}
	arity, err := strconv.ParseUint(e.text(size), 10, 8)
	if err != nil {
		return
	}
	if name.Kind() == "call" {
		fn, args, body := elixirCall(name)
		if len(args) != 0 || body != nil || fn == nil || fn.Kind() != "dot" {
			return
		}
		name = fn
	}
	e.invoke(name, int(arity))
}

// A remote call requires an explicit static receiver. A variable receiver or
// fun.(arg) can still reference a local, but never selects a named function.
func (e elixirScanner) invoke(target *ts.Node, arity int) {
	if target == nil || target.HasError() || arity > 255 {
		return
	}
	switch target.Kind() {
	case "identifier":
		e.completion(target, "")
		if e.functions != nil {
			e.use(target, e.functions, elixirKey(e.text(target), arity), "")
		}
	case "dot":
		left, right := target.ChildByFieldName("left"), target.ChildByFieldName("right")
		owner := e.moduleRef(left)
		if owner == "" {
			if left != nil && left.Kind() == "identifier" {
				e.read(left)
			} else {
				e.expr(left)
			}
		} else if right != nil && right.Kind() == "identifier" {
			e.completion(right, owner)
			key := owner + "\x00" + elixirKey(e.text(right), arity)
			e.reference(right, binding{module: qualified, name: key})
		}
	case "call":
		e.expr(target)
	}
}

func (e elixirScanner) call(n *ts.Node, piped int) {
	target, args, body := elixirCall(n)
	if target == nil {
		return
	}
	name := ""
	if target.Kind() == "identifier" {
		name = e.text(target)
	}
	outer := e
	switch name {
	case "defmodule", "def", "defp", "defmacro", "defmacrop", "defguard", "defguardp", "defprotocol", "defimpl", "defdelegate", "quote", "unquote", "unquote_splicing":
		return
	case "alias", "require", "import":
		e.directive(name, args)
		return
	case "for", "with":
		e = e.child()
	case "if", "unless", "case", "cond", "receive", "try":
		// These forms introduce separate branches below.
	default:
		arity := len(args) + piped
		if body != nil {
			arity++
		}
		e.invoke(target, arity)
	}
	for _, arg := range args {
		if arg.Kind() == "keywords" && e.keyword(arg, "do") != nil {
			for pair := range elixirChildren(arg) {
				branch := e
				if name == "with" && strings.TrimSpace(e.text(pair.ChildByFieldName("key"))) == "else:" {
					branch = outer
				}
				branch.child().expr(pair.ChildByFieldName("value"))
			}
		} else {
			e.expr(arg)
		}
	}
	if body != nil {
		if name == "with" {
			for part := range elixirChildren(body) {
				if part.Kind() == "else_block" {
					outer.child().expr(part)
				} else {
					e.expr(part)
				}
			}
		} else {
			e.block(body, name)
		}
	}
}

func (e elixirScanner) block(n *ts.Node, name string) {
	inner := e.child()
	for part := range elixirChildren(n) {
		switch part.Kind() {
		case "stab_clause":
			inner.clause(part, name != "cond")
		case "else_block", "rescue_block", "catch_block":
			e.child().expr(part)
		case "after_block":
			e.block(part, "cond")
		default:
			inner.expr(part)
		}
	}
}

func (e elixirScanner) clause(n *ts.Node, pattern bool) {
	inner := e.child()
	args, guard := e.splitGuard(n.ChildByFieldName("left"))
	if pattern {
		inner.bindPattern(args)
	} else {
		inner.expr(args)
	}
	inner.expr(guard)
	inner.expr(n.ChildByFieldName("right"))
}
