package lexical

import (
	"bytes"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/syntax"
	ts "github.com/tree-sitter/go-tree-sitter"
)

// async is also a legal identifier. The grammar can treat it as a modifier
// in an expression such as if (async) and lose the rest of the method.
// Retry standalone tokens before expression punctuation. Never replace a
// modifier, and keep the original text and byte offsets for name resolution.
func parseCSharp(p *ts.Parser, src []byte) *ts.Tree {
	tree := syntax.Parse(p, src)
	if tree == nil || !tree.RootNode().HasError() {
		return tree
	}
	root := tree.RootNode()
	var input []byte
	var offsets []uint
	for pos := 0; pos < len(src); {
		next := bytes.Index(src[pos:], []byte("async"))
		if next < 0 {
			break
		}
		start := pos + next
		pos = start + len("async")
		tail := bytes.TrimLeft(src[pos:], " \t\r\n")
		if len(tail) == 0 || strings.IndexByte(")}];,.?:!&|", tail[0]) < 0 {
			continue
		}
		n := root.DescendantForByteRange(uint(start), uint(pos))
		if n == nil || n.StartByte() != uint(start) || n.EndByte() != uint(pos) || (n.Kind() != "async" && n.Kind() != "identifier") {
			continue
		}
		if input == nil {
			input = bytes.Clone(src)
		}
		input[start] = '_'
		offsets = append(offsets, uint(start))
	}
	if input == nil {
		return tree
	}
	retry := syntax.Parse(p, input)
	if retry == nil {
		return tree
	}
	if !csRecoveredIdentifiers(retry.RootNode(), offsets) {
		retry.Close()
		return tree
	}
	tree.Close()
	return retry
}

func csRecoveredIdentifiers(root *ts.Node, offsets []uint) bool {
	if root.HasError() {
		return false
	}
	for _, off := range offsets {
		end := off + uint(len("async"))
		id := root.DescendantForByteRange(off, end)
		if id == nil || id.Kind() != "identifier" || id.StartByte() != off || id.EndByte() != end {
			return false
		}
	}
	return true
}
