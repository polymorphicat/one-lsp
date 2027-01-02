package syntax

import (
	"bytes"
	"cmp"
	"slices"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	ts "github.com/tree-sitter/go-tree-sitter"
)

type FormatOptions struct {
	TabSize      int  `json:"tabSize"`
	InsertSpaces bool `json:"insertSpaces"`
}

// Format changes horizontal whitespace between known syntax nodes. Only
// unambiguous blocks can change indentation. Never rewrite a token.
func Format(src []byte, grammar *ts.Language, language string, opts FormatOptions) []protocol.TextEdit {
	edits := []protocol.TextEdit{}
	if grammar == nil || len(src) == 0 || language == "cmake" {
		return edits
	}
	var changes []spacingChange
	const maxChanges = 16384
	replace := func(start, end int, want string) {
		if len(changes) > maxChanges {
			return
		}
		old := src[start:end]
		if string(old) != want && len(bytes.Trim(old, " \t")) == 0 {
			changes = append(changes, spacingChange{start, end, want})
		}
	}
	gap := func(a, b *ts.Node, want string) {
		if !a.IsExtra() && !b.IsExtra() && a.EndByte() <= b.StartByte() {
			replace(int(a.EndByte()), int(b.StartByte()), want)
		}
	}
	layout := newLayout(src, opts)
	var macros map[string]bool
	if language == "c" {
		macros = cFunctionMacros(src)
		layout.keepLabels = true
	}
	format := func(root *ts.Node) {
		cursor := root.Walk()
		defer cursor.Close()
		for {
			n := cursor.Node()
			kind := n.Kind()
			if n.IsNamed() && !opaqueForFormatting(kind) && !cMacroCall(n, kind, src, macros) &&
				!(language == "shellscript" && shellOpaque(kind)) {
				switch language {
				case "groovy", "gradle":
					if kind == "closure" {
						layout.braced(n, replace, nil)
					}
					if kind == "local_variable_declaration" || kind == "formal_parameter" {
						operatorSpacing(n, "variable_declarator", gap)
					}
				case "dart":
					dartSpacing(n, kind, gap)
				case "php":
					phpSpacing(n, kind, gap)
				case "shellscript":
					layout.shell(n, kind, gap, replace)
				case "zig":
					zigSpacing(n, kind, gap)
				case "rust":
					rustSpacing(n, kind, gap)
				case "kotlin":
					kotlinSpacing(n, kind, gap)
				case "haskell":
					if kind == "apply" {
						haskellCallSpacing(n, gap)
					}
				case "clojure":
					if kind == "list_lit" {
						clojureCallSpacing(src, n, gap)
					}
				case "powershell":
					if kind == "command" {
						powerShellCallSpacing(src, n, gap)
					}
				}
				if language != "shellscript" {
					operatorSpacing(n, kind, gap)
					switch language {
					case "lua":
						layout.lua(n, kind, gap, replace)
					case "python":
						pythonSpacing(n, kind, gap)
					case "scala":
						layout.scala(n, kind, gap, replace)
					default:
						layout.block(n, kind, gap, replace)
					}
				}
				switch kind {
				case "arguments", "argument_list", "value_arguments", "parameters", "parameter_list", "formal_parameters", "function_value_parameters", "class_parameters":
					listSpacing(n, gap)
				}
				if cursor.GotoFirstChild() {
					continue
				}
			}
			for !cursor.GotoNextSibling() {
				if !cursor.GotoParent() {
					return
				}
			}
		}
	}
	withTree(src, grammar, func(tree *ts.Tree) {
		root := tree.RootNode()
		if !root.HasError() {
			format(root)
		} else if language == "c" {
			// An unexpanded calling convention can break a declaration
			// elsewhere in the file. Only recover whole, well-formed
			// top-level functions outside preprocessor branches.
			for i, count := uint(0), root.NamedChildCount(); i < count; i++ {
				n := root.NamedChild(i)
				if n.Kind() == "function_definition" && !n.HasError() {
					format(n)
				}
			}
		}
	})
	if len(changes) == 0 || len(changes) > maxChanges {
		return edits
	}
	slices.SortFunc(changes, func(a, b spacingChange) int { return cmp.Compare(a.start, b.start) })
	changes = slices.Compact(changes)
	for i := 1; i < len(changes); i++ {
		if changes[i].start == changes[i-1].start || changes[i].start < changes[i-1].end {
			return edits
		}
	}
	if language == "scala" {
		changes = scalaSafeChanges(src, grammar, changes)
	}
	if len(changes) == 0 {
		return edits
	}
	position := Positions(src)
	for _, e := range changes {
		edits = append(edits, protocol.TextEdit{Range: protocol.Range{Start: position(e.start), End: position(e.end)}, NewText: e.want})
	}
	return edits
}

type spacingChange struct {
	start, end int
	want       string
}

func opaqueForFormatting(kind string) bool {
	return strings.Contains(kind, "string") || strings.Contains(kind, "comment") ||
		strings.Contains(kind, "heredoc") || strings.HasPrefix(kind, "preproc_") ||
		kind == "macro_invocation" || kind == "token_tree" || kind == "regex" ||
		kind == "command_substitution" || kind == "template_literal"
}

type spaceBetween func(left, right *ts.Node, want string)

func listSpacing(n *ts.Node, gap spaceBetween) {
	count := n.ChildCount()
	if count < 2 || n.Child(0).Kind() != "(" || n.Child(count-1).Kind() != ")" {
		return
	}
	prev := n.Child(0)
	for i := uint(1); i < count; i++ {
		next := n.Child(i)
		switch {
		case prev.Kind() == "(" || next.Kind() == ")" || next.Kind() == ",":
			gap(prev, next, "")
		case prev.Kind() == ",":
			gap(prev, next, " ")
		}
		prev = next
	}
}
