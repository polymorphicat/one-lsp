package lexical

import (
	"bytes"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	ts "github.com/tree-sitter/go-tree-sitter"
)

// PowerShell looks up commands and variables in distinct, case-insensitive
// namespaces. Keep original spellings in the outline and ranges in the file.
type powerShellScan struct {
	*builder
	scope  *scope
	locals *scope         // Nearest script, script block expression or function.
	region protocol.Range // Enclosing function or block, zero at file scope.
	source protocol.Range // Last dot source visible at this point.
	owner  string
	pester *powerShellPester // Only during discovery in a test container.
}

func (b *builder) scanPowerShell(root *ts.Node, path string) {
	ps := powerShellScan{builder: b, scope: b.top, locals: b.top}
	if root.IsError() {
		// A syntax error late in a script can replace the entire program
		// with an ERROR node. Only recover an unbroken prefix of complete
		// declarations. An unmatched brace may hide a nested scope.
		start := uint(0)
		for i, count := uint(0), root.NamedChildCount(); i < count; i++ {
			child := root.NamedChild(i)
			gap := ps.src[start:child.StartByte()]
			if start == 0 {
				gap = bytes.TrimPrefix(gap, []byte("\uFEFF"))
			}
			if len(bytes.Trim(gap, " \t\r\n;")) != 0 || child.HasError() || child.IsMissing() {
				break
			}
			switch child.Kind() {
			case "comment":
			case "function_statement":
				ps.function(child)
			default:
				return
			}
			start = child.EndByte()
		}
		return
	}
	if strings.HasSuffix(strings.ToLower(path), ".tests.ps1") {
		ps.pester = &powerShellPester{}
	}
	if filepath.Base(path) == "build.ps1" {
		b.spaces = ps.buildInputs(root)
	}
	ps.walk(root)
}

// The grammar requires a statement and returns an ERROR for an empty
// script, even when it only contains complete comments. Do not insert a
// synthetic statement or accept a partially typed block as a comment.
func powerShellTriviaOnly(src []byte) bool {
	src = bytes.TrimPrefix(src, []byte("\uFEFF"))
	for {
		src = bytes.TrimLeft(src, " \t\r\n")
		switch {
		case len(src) == 0:
			return true
		case src[0] == '#':
			end := bytes.IndexAny(src, "\r\n")
			if end < 0 {
				return true
			}
			src = src[end:]
		case bytes.HasPrefix(src, []byte("<#")):
			_, rest, closed := bytes.Cut(src[2:], []byte("#>"))
			if !closed {
				return false
			}
			src = rest
		default:
			return false
		}
	}
}

func powerShellName(name string) bool {
	if name == "" {
		return false
	}
	for i, r := range name {
		if r != '_' && !unicode.IsLetter(r) && !(i > 0 && (r == '-' || unicode.IsDigit(r))) {
			return false
		}
	}
	return true
}

// Ignore provider drives, remoting variables, and computed names. Both
// $name and ${name} denote the same variable. @name splats its value.
func powerShellVariable(text string) (string, string) {
	if len(text) < 2 || text[0] != '$' && text[0] != '@' {
		return "", ""
	}
	name := text[1:]
	if strings.HasPrefix(name, "{") && strings.HasSuffix(name, "}") {
		name = name[1 : len(name)-1]
	}
	qualifier := ""
	if prefix, tail, ok := strings.Cut(name, ":"); ok {
		qualifier, name = strings.ToLower(prefix), tail
		if qualifier != "local" && qualifier != "script" {
			return "", ""
		}
	}
	if !powerShellName(name) {
		return "", ""
	}
	return "$" + strings.ToLower(name), qualifier
}

func (ps *powerShellScan) read(n *ts.Node, key, qualifier string) {
	if key == "" {
		return
	}
	s := ps.scope
	if qualifier == "script" {
		s = ps.top
	}
	if qualifier == "" {
		ps.use(n, s, key, "")
	}
	t, ok := s.lookup(key)
	if qualifier == "local" {
		t, ok = ps.local(key)
	}
	// A later source can replace an existing command. Retain the source
	// site with the key so two uses need not resolve to the same file.
	if ps.source != (protocol.Range{}) && qualifier == "" &&
		(!ok || key[0] != '$' && protocol.Compare(t.span.Start, ps.source.Start) < 0) {
		ps.reference(n, binding{module: included, name: key, span: ps.source})
	} else if ok && t.module == "" {
		ps.reference(n, t)
	} else if !ok && qualifier == "" && key[0] != '$' && ps.owner != "" {
		// Resolve only unbound commands inside function bodies, after checking
		// the module's build recipe. Top-level execution order can differ.
		ps.reference(n, binding{module: psModuleCommand, name: key})
	}
}

// A statement block is a control-flow boundary, not a new local scope.
// A write to an existing parameter inside an if still names that parameter.
func (ps *powerShellScan) local(key string) (binding, bool) {
	for s := ps.scope; s != nil; s = s.parent {
		if t, ok := s.names[key]; ok {
			return t, true
		}
		if s == ps.locals {
			break
		}
	}
	return binding{}, false
}

func (ps *powerShellScan) variable(id *ts.Node) {
	key, qualifier := powerShellVariable(ps.text(id))
	if key == "" {
		return
	}
	if qualifier == "script" && ps.scope != ps.top {
		// Writing an explicit script variable does not declare a local.
		ps.read(id, key, qualifier)
		return
	}
	if t, ok := ps.local(key); ok {
		ps.reference(id, t)
		return
	}
	export := ""
	if ps.scope == ps.top {
		export = key
	}
	ps.defineKey(id, ps.scope, 13, key, export)
}

// Assignment grammar wraps a variable in expression nodes. Descend only
// through a single operand or a type constraint, never an index or member.
func powerShellAssigned(n *ts.Node) *ts.Node {
	for n != nil {
		switch n.Kind() {
		case "variable":
			return n
		case "cast_expression":
			n = n.NamedChild(1)
		case "left_assignment_expression", "logical_expression", "bitwise_expression",
			"comparison_expression", "additive_expression", "multiplicative_expression",
			"format_expression", "range_expression", "array_literal_expression",
			"unary_expression", "expression_with_unary_operator":
			if n.NamedChildCount() != 1 {
				return nil
			}
			n = n.NamedChild(0)
		default:
			return nil
		}
	}
	return nil
}

func (ps *powerShellScan) nested(n *ts.Node) powerShellScan {
	inner := *ps
	inner.pester = nil
	inner.scope = &scope{parent: ps.scope}
	if n.Kind() == "function_statement" || n.Kind() == "script_block_expression" {
		inner.locals = inner.scope
	}
	inner.region = ps.span(n)
	return inner
}

func (ps *powerShellScan) function(n *ts.Node) {
	inner := ps.nested(n)
	for i, count := uint(0), n.NamedChildCount(); i < count; i++ {
		child := n.NamedChild(i)
		if child.Kind() != "function_name" {
			inner.walk(child)
			continue
		}
		name := ps.text(child)
		if !powerShellName(name) {
			continue
		}
		key, export := strings.ToLower(name), ""
		if ps.scope == ps.top {
			export = key
		} else if ps.owner != "" {
			ps.addMember(ps.owner, symbol{name, 12, ps.span(child)})
		}
		ps.defineKey(child, ps.scope, 12, key, export)
		inner.owner = name
	}
}

func (ps *powerShellScan) walk(n *ts.Node) {
	if n == nil || n.IsMissing() || n.IsError() {
		return
	}
	switch n.Kind() {
	case "comment", "class_statement", "enum_statement", "attribute_list":
		return
	case "function_statement":
		ps.function(n)
		return
	case "script_block_expression", "statement_block":
		// Assignments in a conditional block cannot establish a binding
		// after the block. Keep declarations visible inside it only.
		if n.Kind() == "statement_block" && n.Parent().Kind() == "named_block" {
			ps.children(n) // begin, process and end share the function scope.
			return
		}
		inner := ps.nested(n)
		if ps.pester != nil && n.Kind() == "script_block_expression" && ps.pesterBlock(n, &inner) {
			return
		}
		inner.children(n)
		return
	case "script_parameter":
		for i, count := uint(0), n.NamedChildCount(); i < count; i++ {
			child := n.NamedChild(i)
			if child.Kind() == "variable" {
				ps.variable(child)
			} else {
				ps.walk(child)
			}
		}
		return
	case "assignment_expression":
		if id := powerShellAssigned(n.NamedChild(0)); id != nil && !n.HasError() {
			// The initializer sees the previous environment. The first
			// ordinary assignment in a function creates a new local.
			ps.walk(n.ChildByFieldName("value"))
			ps.variable(id)
			return
		}
	case "foreach_statement":
		var variable *ts.Node
		for i, count := uint(0), n.NamedChildCount(); i < count; i++ {
			child := n.NamedChild(i)
			switch child.Kind() {
			case "variable":
				variable = child
			case "statement_block":
				inner := ps.nested(child)
				inner.variable(variable)
				inner.children(child)
			default:
				ps.walk(child)
			}
		}
		return
	case "command":
		ps.command(n)
		return
	case "variable":
		key, qualifier := powerShellVariable(ps.text(n))
		ps.read(n, key, qualifier)
		return
	}
	ps.children(n)
}

func (ps *powerShellScan) children(n *ts.Node) {
	for i, count := uint(0), n.NamedChildCount(); i < count; i++ {
		ps.walk(n.NamedChild(i))
	}
}
