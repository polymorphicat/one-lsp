package lexical

import (
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	ts "github.com/tree-sitter/go-tree-sitter"
)

// Pester discovers Describe and Context bodies before running their tests.
// A BeforeAll source belongs to the run phase. Keep its source position for
// child It bodies without promoting the path to a file-level import.
type powerShellPester struct {
	group     bool
	setup     protocol.Range
	outer     protocol.Range
	uncertain bool
}

func (ps *powerShellScan) pesterBlock(block *ts.Node, inner *powerShellScan) bool {
	// Match only the final, direct block argument of a standalone command.
	// A block passed through an array, assignment or invocation operator
	// has no proven Pester execution context.
	cmd := block
	for _, kind := range []string{"unary_expression", "array_literal_expression", "command_elements", "command"} {
		cmd = cmd.Parent()
		if cmd == nil || cmd.Kind() != kind {
			return false
		}
	}
	if cmd.NamedChildCount() != 2 || !powerShellStatement(cmd) || cmd.EndByte() != block.EndByte() {
		return false
	}
	container := cmd.Parent().Parent().Parent()
	if container == nil || container.Kind() != "program" && container.Kind() != "script_block_body" {
		return false
	}
	id := cmd.ChildByFieldName("command_name")
	if id == nil || id.Kind() != "command_name" || id.HasError() {
		return false
	}
	key := strings.ToLower(ps.text(id))
	if _, shadowed := ps.scope.lookup(key); shadowed {
		return false
	}
	p := ps.pester
	switch key {
	case "beforeall":
		args := strings.TrimSpace(string(ps.src[id.EndByte():block.StartByte()]))
		if args != "" && !strings.EqualFold(args, "-ScriptBlock") {
			return false
		}
		first := len(ps.refs)
		inner.children(block)
		// Reuse the setup's normal source graph only if it is unambiguous.
		// No conditional or nested source can prove a shared binding.
		for _, r := range ps.refs[first:] {
			if r.target.name == "" && r.target.module != "" && r.target.span != inner.region {
				p.uncertain = true
			}
		}
		// A setup-local function may override one in the sourced file.
		for name := range inner.scope.names {
			if !strings.HasPrefix(name, "$") {
				p.uncertain = true
			}
		}
		if inner.source != ps.source {
			if p.setup != (protocol.Range{}) {
				p.uncertain = true
			}
			p.setup, p.outer = inner.source, ps.source
		}
		return true
	case "describe", "context":
		child := *p
		child.group = true
		inner.pester = &child
	case "it":
		if p.group {
			switch {
			case p.uncertain, p.setup != (protocol.Range{}) && ps.source != p.outer:
				inner.source = protocol.Range{}
			case p.setup != (protocol.Range{}):
				inner.source = p.setup
			}
		}
	}
	return false
}
