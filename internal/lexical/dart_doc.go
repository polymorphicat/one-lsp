package lexical

import (
	"bytes"
	"strings"
	"unicode"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	ts "github.com/tree-sitter/go-tree-sitter"
)

const dartDoc = "\x00dartDoc:"

// Dartdoc resolves a link in the declaration's scope, including its formal
// parameters. The comments precede that scope in the syntax tree. Keep a
// temporary parent pointer until the declaration has been visited.
func (d *dartScanner) docScope(decl *ts.Node, s *scope) {
	if doc := d.docs[decl.Id()]; doc != nil {
		doc.parent = s
	}
}

func (d *dartScanner) documentation(n *ts.Node, s *scope) {
	if prev := n.PrevNamedSibling(); prev != nil && prev.Kind() == "documentation_comment" {
		return
	}
	doc := &scope{parent: s}
	var fence string
	before := len(d.uses)
	for n != nil && n.Kind() == "documentation_comment" {
		at, pt := n.StartByte(), n.StartPosition()
		for line := range bytes.SplitSeq(d.src[at:n.EndByte()], []byte{'\n'}) {
			content := strings.TrimLeft(string(line), " \t/*")
			if fence != "" {
				if strings.HasPrefix(content, fence) {
					fence = ""
				}
			} else if strings.HasPrefix(content, "\x60\x60\x60") || strings.HasPrefix(content, "~~~") {
				fence = content[:3]
			} else if bytes.IndexByte(line, '[') >= 0 {
				d.docLine(string(line), at, pt, doc)
			}
			at += uint(len(line) + 1)
			pt.Row++
			pt.Column = 0
		}
		n = n.NextNamedSibling()
	}
	if len(d.uses) == before {
		return
	}
	for n != nil && (n.IsExtra() || n.Kind() == "annotation") {
		n = n.NextNamedSibling()
	}
	if n == nil {
		d.uses = d.uses[:before]
		return
	}
	if d.docs == nil {
		d.docs = make(map[uintptr]*scope)
	}
	d.docs[n.Id()] = doc
}

func dartDocPath(path string) bool {
	if path == "" || strings.Count(path, ".") >= 4 {
		return false
	}
	for name := range strings.SplitSeq(path, ".") {
		if name == "" {
			return false
		}
		for i, r := range name {
			if r != '_' && r != '$' && !unicode.IsLetter(r) && !(i != 0 && unicode.IsDigit(r)) {
				return false
			}
		}
	}
	return true
}

// Accept only bracketed Dart names. Skip code spans, escaped brackets,
// images, and Markdown links whose destination is not a Dart symbol.
func (d *dartScanner) docLine(line string, offset uint, pt ts.Point, s *scope) {
	inline := false
	for i := 0; i < len(line); i++ {
		switch line[i] {
		case '\\':
			i++
			continue
		case '\x60':
			inline = !inline
			continue
		case '[':
			if inline || i > 0 && strings.ContainsRune("!]", rune(line[i-1])) {
				continue
			}
		default:
			continue
		}
		end := strings.IndexByte(line[i+1:min(i+514, len(line))], ']')
		if end < 0 {
			continue
		}
		start := i + 1
		i = start + end
		if i+1 < len(line) && strings.ContainsRune("([", rune(line[i+1])) {
			continue
		}
		path := line[start:i]
		if !dartDocPath(path) {
			continue
		}
		linkStart := start
		root, _, _ := strings.Cut(path, ".")
		for name := range strings.SplitSeq(path, ".") {
			finish := start + len(name)
			sp := pt
			sp.Column += uint(start)
			ep := pt
			ep.Column += uint(finish)
			span := protocol.Range{Start: d.point(sp, offset+uint(start)), End: d.point(ep, offset+uint(finish))}
			d.recordUse(use{span, s, root, dartDoc + line[linkStart:finish]})
			start = finish + 1
		}
	}
}
