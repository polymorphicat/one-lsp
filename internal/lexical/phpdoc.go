package lexical

import (
	"bytes"
	"regexp"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	ts "github.com/tree-sitter/go-tree-sitter"
)

// Limit annotation lookups to the type part of common PHPDoc tags. Plain
// comments, variable names and the free-form description are not references.
var docType = regexp.MustCompile(`^[ \t]*(?:/\*\*|\*)[ \t]*@(?:(?:phpstan|psalm)-)?(?:param|return|var|throws|extends|implements|property(?:-read|-write)?)[ \t]+`)

func (b *builder) phpDoc(n *ts.Node, s *scope) {
	src := b.src[n.StartByte():n.EndByte()]
	if !bytes.HasPrefix(src, []byte("/**")) {
		return
	}
	pt, offset := n.StartPosition(), n.StartByte()
	for line := range bytes.SplitSeq(src, []byte{'\n'}) {
		if tag := docType.Find(line); tag != nil {
			b.docNames(line, len(tag), pt, offset, s)
		}
		offset += uint(len(line)) + 1
		pt.Row++
		pt.Column = 0
	}
}

func (b *builder) docNames(line []byte, start int, pt ts.Point, offset uint, s *scope) {
	point := func(i int) protocol.Position {
		return b.point(ts.Point{Row: pt.Row, Column: pt.Column + uint(i)}, offset+uint(i))
	}
	depth := 0
	for i := start; i < len(line); {
		switch line[i] {
		case ' ', '\t':
			if depth == 0 {
				return
			}
		case '(', '<', '[', '{':
			depth++
		case ')', '>', ']', '}':
			if depth == 0 {
				return
			}
			depth--
		case '$', '*', '\'', '"':
			return
		default:
			if docIdentifier(line[i]) {
				first := i
				for i < len(line) && (docIdentifier(line[i]) || line[i] >= '0' && line[i] <= '9') {
					i++
				}
				name := namespaceName(string(line[first:i]))
				b.uses = append(b.uses, use{protocol.Range{Start: point(first), End: point(i)}, s, name, ""})
				continue
			}
		}
		i++
	}
}

func docIdentifier(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '_' || c == '\\' || c >= 0x80
}
