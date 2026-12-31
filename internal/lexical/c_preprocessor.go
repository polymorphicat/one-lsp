package lexical

import (
	"bytes"
	"strings"

	ts "github.com/tree-sitter/go-tree-sitter"
)

// A literal #if can be decided without compiler flags. Only trust actual
// directive nodes, never token-like text in comments, strings or macros.
// Blanking inactive bytes keeps offsets and lines stable for the original
// UTF-16 position map. A branch depending on a build flag stays unresolved.
func parseActiveC(p *ts.Parser, src []byte) (*ts.Tree, []byte) {
	tree := p.Parse(src, nil)
	if tree == nil || !bytes.Contains(src, []byte("if")) {
		return tree, src
	}
	var active []byte
	mask := func(start, end uint) {
		if start >= end {
			return
		}
		if active == nil {
			active = bytes.Clone(src)
		}
		for i := start; i < end; i++ {
			if active[i] != '\r' && active[i] != '\n' {
				active[i] = ' '
			}
		}
	}
	root := tree.RootNode()
	for pos := 0; pos < len(src); {
		next := bytes.IndexByte(src[pos:], '#')
		if next < 0 {
			break
		}
		off := pos + next
		pos = off + 1
		if (active != nil && active[off] != '#') || !bytes.HasPrefix(bytes.TrimLeft(src[pos:], " \t"), []byte("if")) {
			continue
		}
		group := root.NamedDescendantForByteRange(uint(off), uint(pos))
		if group == nil || group.Kind() != "preproc_if" || group.StartByte() != uint(off) {
			continue
		}
		start, end, known := cActiveBranch(group, src)
		if known {
			mask(group.StartByte(), start)
			mask(end, group.EndByte())
		}
	}
	if active == nil {
		return tree, src
	}
	tree.Close()
	return p.Parse(active, nil), active
}

// Return the contents of the selected arm, without the directive lines.
func cActiveBranch(group *ts.Node, src []byte) (uint, uint, bool) {
	last := group.Child(group.ChildCount() - 1)
	if last == nil || last.Kind() != "#endif" || last.IsMissing() {
		return 0, 0, false
	}
	end := last.StartByte()
	for arm := group; arm != nil; arm = arm.ChildByFieldName("alternative") {
		directive := arm.Child(0)
		if directive == nil {
			return 0, 0, false
		}
		if arm.Kind() != "preproc_else" {
			cond := arm.ChildByFieldName("condition")
			if cond == nil || cond.HasError() {
				return 0, 0, false
			}
			directive = cond
			for cond.Kind() == "parenthesized_expression" && cond.NamedChildCount() == 1 {
				cond = cond.NamedChild(0)
			}
			if cond.Kind() != "number_literal" {
				return 0, 0, false
			}
			switch strings.TrimRight(cond.Utf8Text(src), "uUlL") {
			case "0":
				continue
			case "1":
			default:
				return 0, 0, false
			}
		}
		if next := arm.ChildByFieldName("alternative"); next != nil {
			end = next.StartByte()
		}
		if directive.EndByte() >= end {
			return 0, 0, false
		}
		newline := bytes.IndexByte(src[directive.EndByte():end], '\n')
		if newline < 0 {
			return 0, 0, false
		}
		return directive.EndByte() + uint(newline) + 1, end, true
	}
	return end, end, true
}
