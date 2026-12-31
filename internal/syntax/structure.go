package syntax

import (
	"bytes"
	"go/ast"
	"go/parser"
	"go/token"
	"sort"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	ts "github.com/tree-sitter/go-tree-sitter"
)

type Selection struct {
	Range  protocol.Range `json:"range"`
	Parent *Selection     `json:"parent,omitempty"`
}
type Fold struct {
	Start uint32 `json:"startLine"`
	End   uint32 `json:"endLine"`
}

// Visit named nodes in source order, parents first. A nil grammar selects
// Go's parser. The request never retains a tree, a node, or a source buffer.
func visit(src []byte, grammar *ts.Language, emit func(int, int)) {
	if grammar == nil {
		fs := token.NewFileSet()
		root, _ := parser.ParseFile(fs, "", src, parser.ParseComments|parser.SkipObjectResolution)
		if root == nil {
			return
		}
		file := fs.File(root.Pos())
		if file == nil {
			return
		}
		ast.Inspect(root, func(n ast.Node) bool {
			if n != nil && n != root && n.Pos().IsValid() && n.End() >= n.Pos() {
				emit(file.Offset(n.Pos()), file.Offset(n.End()))
			}
			return true
		})
		return
	}
	visitNamed(src, grammar, func(n *ts.Node) {
		emit(int(n.StartByte()), int(n.EndByte()))
	})
}

// Nodes are borrowed for the callback and visited parent-first in source order.
func visitNamed(src []byte, grammar *ts.Language, visit func(*ts.Node)) {
	withTree(src, grammar, func(tree *ts.Tree) { walkNamed(tree, visit) })
}

func walkNamed(tree *ts.Tree, visit func(*ts.Node)) {
	cursor := tree.Walk()
	defer cursor.Close()
	if !cursor.GotoFirstChild() {
		return
	}
	for {
		n := cursor.Node()
		if n.IsNamed() {
			visit(n)
		}
		if cursor.GotoFirstChild() {
			continue
		}
		for !cursor.GotoNextSibling() {
			if !cursor.GotoParent() {
				return
			}
		}
	}
}

func lineStarts(src []byte) []int {
	lines := []int{0}
	for i, b := range src {
		if b == '\n' {
			lines = append(lines, i+1)
		}
	}
	return lines
}

func Folds(src []byte, grammar *ts.Language) []Fold {
	lines := lineStarts(src)
	out := []Fold{}
	visit(src, grammar, func(a, b int) {
		if b <= a || len(out) >= 5000 {
			return
		}
		i := sort.SearchInts(lines, a+1) - 1
		j := sort.SearchInts(lines, b) - 1
		if j <= i {
			return
		}
		// Leave a closing delimiter visible when it occupies its own line.
		switch string(bytes.TrimSpace(src[lines[j]:b])) {
		case "}", ");", ")", "]", "end", "fi", "done", "esac":
			j--
		}
		if j <= i || len(out) > 0 && out[len(out)-1].Start == uint32(i) {
			return
		}
		out = append(out, Fold{uint32(i), uint32(j)})
	})
	return out
}

// Positions converts byte boundaries to LSP UTF-16 positions in the supplied text.
func Positions(src []byte) func(int) protocol.Position {
	lines := lineStarts(src)
	var extra []int
	for i := 0; i < len(src); {
		r, n := utf8.DecodeRune(src[i:])
		for j := utf16.RuneLen(r); j < n; j++ {
			extra = append(extra, i+j)
		}
		i += n
	}
	return func(off int) protocol.Position {
		l := sort.SearchInts(lines, off+1) - 1
		return protocol.Position{Line: uint32(l), Character: uint32(off - lines[l] - sort.SearchInts(extra, off) + sort.SearchInts(extra, lines[l]))}
	}
}

func Selections(src []byte, grammar *ts.Language, positions []protocol.Position) []*Selection {
	pos := Positions(src)
	root := &Selection{Range: protocol.Range{End: pos(len(src))}}
	out := make([]*Selection, len(positions))
	depth := make([]int, len(positions))
	order := make([]int, len(positions))
	for i, p := range positions {
		order[i] = i
		out[i] = root
		if protocol.Compare(p, root.Range.End) > 0 {
			out[i] = &Selection{Range: protocol.Range{Start: p, End: p}}
		}
	}
	sort.Slice(order, func(i, j int) bool { return protocol.Compare(positions[order[i]], positions[order[j]]) < 0 })
	visit(src, grammar, func(a, b int) {
		if a >= b {
			return
		}
		r := protocol.Range{Start: pos(a), End: pos(b)}
		k := sort.Search(len(order), func(k int) bool { return protocol.Compare(positions[order[k]], r.Start) >= 0 })
		for _, i := range order[k:] {
			if !r.Contains(positions[i]) {
				break
			}
			prev := out[i].Range
			if r == prev || protocol.Compare(r.Start, prev.Start) < 0 || protocol.Compare(r.End, prev.End) > 0 || depth[i] >= 96 {
				continue
			}
			out[i] = &Selection{Range: r, Parent: out[i]}
			depth[i]++
		}
	})
	return out
}
