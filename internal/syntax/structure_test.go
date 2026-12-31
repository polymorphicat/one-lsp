package syntax_test

import (
	"testing"

	"github.com/polymorphicat/one-lsp/internal/lexical"
	"github.com/polymorphicat/one-lsp/internal/protocol"
	"github.com/polymorphicat/one-lsp/internal/syntax"
)

func TestNestedUnicodeSelections(t *testing.T) {
	code := []byte("function main() {\r\n  const msg = '😀'; work(2);\r\n}\r\n")
	g := lexical.Grammar("test.js")
	at := protocol.Position{Line: 1, Character: 21}
	list := syntax.Selections(code, g, []protocol.Position{at, {Line: 0, Character: 10}, at})
	if len(list) != 3 || list[0].Range != list[2].Range {
		t.Fatalf("selection order %v", list)
	}
	if list[0].Range.Start.Character != 20 || list[0].Range.End.Character != 24 {
		t.Fatal(list[0].Range)
	}
	for _, n := range list {
		for ; n.Parent != nil; n = n.Parent {
			r, outer := n.Range, n.Parent.Range
			if r == outer || protocol.Compare(r.Start, outer.Start) < 0 || protocol.Compare(r.End, outer.End) > 0 {
				t.Fatalf("not nested %v in %v", r, outer)
			}
		}
	}
	folds := syntax.Folds(code, g)
	if len(folds) != 1 || folds[0].Start != 0 || folds[0].End != 1 {
		t.Fatal(folds)
	}
}

func TestGoRecoveryAndEmptyBuffer(t *testing.T) {
	for _, src := range []string{"", "package broken\nfunc (", "package x\nfunc f(){\n  println(42)\n}\n"} {
		_ = syntax.Folds([]byte(src), nil)
		got := syntax.Selections([]byte(src), nil, []protocol.Position{{}})
		if len(got) != 1 || got[0] == nil {
			t.Fatalf("%q absent selection", src)
		}
	}
}
