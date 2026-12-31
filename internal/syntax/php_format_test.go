package syntax_test

import (
	"testing"

	"github.com/polymorphicat/one-lsp/internal/lexical"
	"github.com/polymorphicat/one-lsp/internal/protocol"
	"github.com/polymorphicat/one-lsp/internal/syntax"
)

func TestPHPFormatting(t *testing.T) {
	const original = `<?php
class A {
    private ?B $item=null;
    public function __construct(public int $n=2) {}
    public function read(?B $b=null) :?B {
        return $b ? $b  ?->  run( arg :B :: LOCAL ) : $this -> item;
    }
}
// $n=2
echo '$n=2 ?-> x';
`
	const expected = `<?php
class A {
    private ?B $item = null;
    public function __construct(public int $n = 2) {}
    public function read(?B $b = null): ?B {
        return $b ? $b?->run(arg: B::LOCAL) : $this->item;
    }
}
// $n=2
echo '$n=2 ?-> x';
`
	grammar := lexical.Grammar("file.php")
	format := func(text string) []protocol.TextEdit {
		return syntax.Format([]byte(text), grammar, "php", syntax.FormatOptions{TabSize: 4, InsertSpaces: true})
	}
	edits := format(original)
	got := original
	limit := len(got)
	for i := len(edits) - 1; i >= 0; i-- {
		e := edits[i]
		start, ok := protocol.Offset(original, e.Range.Start)
		end, valid := protocol.Offset(original, e.Range.End)
		if !ok || !valid || start > end || end > limit {
			t.Fatalf("unexpected edit %+v", e)
		}
		got = got[:start] + e.NewText + got[end:]
		limit = start
	}
	if got != expected || len(format(got)) != 0 {
		t.Fatalf("unexpected or unstable formatting:\n%s", got)
	}
}
