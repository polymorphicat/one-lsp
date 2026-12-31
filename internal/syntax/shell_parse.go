package syntax

import (
	"bytes"

	ts "github.com/tree-sitter/go-tree-sitter"
	bash "github.com/tree-sitter/tree-sitter-bash/bindings/go"
)

var bashGrammar = ts.NewLanguage(bash.Language())

// ParseShell works around tree-sitter-bash treating a literal "((" at the
// start of a double-quoted word as an arithmetic expansion. Escaped dollars
// inside such words can otherwise consume the rest of a valid script.
// The temporary input preserves all offsets. Accept a substitution only
// when the parser confirms the word is a string starting at that quote.
func ParseShell(p *ts.Parser, src []byte) *ts.Tree {
	start := []byte(`"((`)
	if !bytes.Contains(src, start) {
		return p.Parse(src, nil)
	}
	tree := p.Parse(bytes.ReplaceAll(src, start, []byte(`"__`)), nil)
	if tree == nil {
		return nil
	}
	root := tree.RootNode()
	for pos := 0; pos < len(src); {
		next := bytes.Index(src[pos:], start)
		if next < 0 {
			break
		}
		pos += next
		word := root.NamedDescendantForByteRange(uint(pos), uint(pos+len(start)))
		if word == nil || word.Kind() != "string" || word.StartByte() != uint(pos) {
			tree.Close()
			return p.Parse(src, nil)
		}
		pos += len(start)
	}
	return tree
}
