package lexical

import (
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	ts "github.com/tree-sitter/go-tree-sitter"
)

// Keep literal facts only during the existing syntax walk. The shared file
// retains diagnostic spans, never expression trees or the values themselves.
type shellScan struct {
	*builder
	literals map[protocol.Range]bool
}

func (b *builder) shell(root *ts.Node, s *scope) {
	scan := shellScan{builder: b}
	scan.walk(root, s, false, b.partial)
}

// split is true only in a word subject to field splitting. Quoting, assignments,
// arithmetic and other contexts end it. A nested command starts its own words.
func (b *shellScan) walk(n *ts.Node, s *scope, split, disabled bool) {
	if n == nil {
		return
	}
	kind := n.Kind()
	switch kind {
	case "command":
		split = true
		id := n.ChildByFieldName("name")
		name := b.text(id)
		if name == "source" || name == "." {
			arg := n.ChildByFieldName("argument")
			if arg != nil {
				b.module(arg, b.sourcePath(n, arg))
			}
		} else if id != nil && id.NamedChildCount() == 1 && id.NamedChild(0).Kind() == "word" {
			b.use(id, s, name, "")
		}
	case "function_definition":
		id := n.ChildByFieldName("name")
		b.define(id, b.top, 12, b.text(id))
		b.walk(n.ChildByFieldName("body"), &scope{parent: s}, false, disabled)
		return
	case "variable_assignment":
		value := n.ChildByFieldName("value")
		b.assign(n, value, s)
		b.walk(value, s, false, disabled)
		return
	case "variable_name":
		b.use(n, s, "$"+b.text(n), "")
		return
	case "simple_expansion", "expansion":
		if split && !disabled && len(b.problems) < 50 && b.needsQuotes(n, s) {
			b.problems = append(b.problems, protocol.Diagnostic{
				Range: b.span(n), Severity: 3, Code: "SC2086", Source: "one-lsp",
				Message: "Double-quote this expansion to prevent word splitting and filename expansion.",
			})
		}
		split = false
	case "test_command":
		split = n.Child(0) != nil && n.Child(0).Kind() == "["
	case "file_redirect", "herestring_redirect":
		split = true
	case "concatenation", "binary_expression", "unary_expression", "parenthesized_expression":
		// Keep the surrounding word's context.
	default:
		split = false
	}
	declare := kind == "for_statement" || kind == "declaration_command" && n.ChildCount() != 0 && n.Child(0).Kind() != "export"
	first, skip := true, false
	for i, count := uint(0), n.NamedChildCount(); i < count; i++ {
		child := n.NamedChild(i)
		if child.Kind() == "comment" {
			if !disabled && shellDisable2086(b.text(child)) {
				if kind == "program" && first {
					disabled = true
				}
				skip = true
			}
			continue
		}
		// Bare declarations (including "local -a names") and loop
		// variables introduce names even without an assignment.
		switch {
		case declare && kind == "declaration_command" && child.Kind() == "word":
			// Printing a variable or querying a function declares no variable.
			if flag := b.text(child); strings.HasPrefix(flag, "-") && strings.ContainsAny(flag, "pfF") {
				declare = false
			}
		case declare && child.Kind() == "variable_name":
			b.variable(child, s)
		case kind == "command" && child.Kind() == "variable_assignment":
			// A leading NAME=value belongs to this command's environment.
			b.walk(child.ChildByFieldName("value"), s, false, disabled || skip)
		default:
			b.walk(child, s, split, disabled || skip)
		}
		first, skip = false, false
	}
}

// A dynamic source path can be resolved only with an explicit, adjacent
// ShellCheck directive. Keep the path relative for cache relocation and
// never expand variables or execute substitutions.
func (b *shellScan) sourcePath(n, arg *ts.Node) string {
	if prev := n.PrevSibling(); prev != nil && prev.Kind() == "comment" &&
		prev.EndPosition().Row+1 == n.StartPosition().Row &&
		strings.TrimSpace(string(b.src[prev.StartByte()-prev.StartPosition().Column:prev.StartByte()])) == "" {
		fields := strings.Fields(strings.TrimPrefix(b.text(prev), "#"))
		if len(fields) > 1 && fields[0] == "shellcheck" {
			for _, field := range fields[1:] {
				if path, ok := strings.CutPrefix(field, "source="); ok {
					if path == "" || strings.ContainsAny(path, "$`*?~\\") {
						return ""
					}
					return shellCheckSource + path
				}
			}
		}
	}
	switch arg.Kind() {
	case "word", "raw_string", "string":
		path := strings.Trim(b.text(arg), "'\"")
		if !strings.ContainsAny(path, "$`*?~\\") {
			return path
		}
	}
	return ""
}

const shellCheckSource = "\x00shellcheck:"

func (b *shellScan) variable(id *ts.Node, s *scope) binding {
	// Variables and commands have separate namespaces.
	t := binding{span: b.span(id)}
	key := "$" + b.text(id)
	b.declareBinding(s, key, t.span, t)
	b.reference(id, t)
	if s == b.top {
		b.exports[key] = t
		b.outline = append(b.outline, symbol{b.text(id), 13, t.span})
	}
	return t
}

func (b *shellScan) assign(n, value *ts.Node, s *scope) {
	id := n.ChildByFieldName("name")
	if id == nil {
		return
	}
	if id.Kind() == "subscript" {
		if name := id.ChildByFieldName("name"); name != nil {
			b.variable(name, s)
		}
		b.walk(id.ChildByFieldName("index"), s, false, true)
		return
	}
	t := b.variable(id, s)
	if op := n.Child(1); op == nil || op.Kind() != "=" || !b.safeWord(value) {
		return
	}
	if b.literals == nil {
		b.literals = map[protocol.Range]bool{}
	}
	b.literals[t.span] = true
}

func (b *shellScan) safeWord(n *ts.Node) bool {
	if n == nil {
		return false
	}
	switch n.Kind() {
	case "number", "arithmetic_expansion":
		return true
	case "word", "string", "raw_string":
		word := strings.Trim(b.text(n), "'\"")
		return word != "" && !strings.ContainsAny(word, "$ \\*?[\t\n`")
	}
	return false
}

// Cover direct parameters only. Arrays, modifiers and "$@" have different
// quoting rules. Numeric shell parameters cannot introduce word boundaries.
func (b *shellScan) needsQuotes(n *ts.Node, s *scope) bool {
	id := n.NamedChild(0)
	if id == nil || n.NamedChildCount() != 1 {
		return false
	}
	name := b.text(id)
	if raw := b.text(n); raw != "$"+name && raw != "${"+name+"}" {
		return false
	}
	if id.Kind() == "special_variable_name" {
		return name == "*" || name == "0"
	}
	if id.Kind() != "variable_name" {
		return false
	}
	switch name {
	case "BASHPID", "UID", "EUID", "LINENO", "SECONDS", "PPID", "RANDOM", "SHLVL", "OPTIND", "BASH_SUBSHELL":
		return false
	}
	target, bound := s.lookup("$" + name)
	return !bound || !b.literals[target.span]
}

func shellDisable2086(comment string) bool {
	tokens := strings.Fields(strings.TrimPrefix(comment, "#"))
	if len(tokens) < 2 || tokens[0] != "shellcheck" {
		return false
	}
	for _, setting := range tokens[1:] {
		value, ok := strings.CutPrefix(setting, "disable=")
		if !ok {
			continue
		}
		for code := range strings.SplitSeq(value, ",") {
			if code == "SC2086" || code == "2086" || code == "all" {
				return true
			}
		}
	}
	return false
}
