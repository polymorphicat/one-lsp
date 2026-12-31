package syntax_test

import (
	"testing"

	"github.com/polymorphicat/one-lsp/internal/jvm"
	"github.com/polymorphicat/one-lsp/internal/protocol"
	"github.com/polymorphicat/one-lsp/internal/syntax"
)

func TestScalaFormat(t *testing.T) {
	grammar := jvm.Grammar("Test.scala")
	opts := syntax.FormatOptions{TabSize: 2, InsertSpaces: true}
	for _, tc := range []struct{ before, after string }{
		{"object X{\n def f={\nwhile( x+1<y ){\n a=f( x+1 , -y )\n }\n }\n}", "object X {\n  def f = {\n    while (x + 1 < y) {\n      a = f(x + 1, -y)\n    }\n  }\n}"},
		{"object X:\n  def f =\n    val x=1\n    x+2\n", "object X:\n  def f =\n    val x = 1\n    x + 2\n"},
		{"object X {\n def f =\n  val x=1\n  x+2\n}", "object X {\n def f =\n  val x = 1\n  x + 2\n}"},
		{"object X { def +(n: Int) = -n; val x = \"a+b\"; val y = a/*+*/+b }", "object X { def +(n: Int) = -n; val x = \"a+b\"; val y = a/*+*/+ b }"},
		{"object X { def f = (x+1 }", "object X { def f = (x+1 }"},
	} {
		edits := syntax.Format([]byte(tc.before), grammar, "scala", opts)
		got, limit := tc.before, len(tc.before)
		for i := len(edits) - 1; i >= 0; i-- {
			e := edits[i]
			a, ok := protocol.Offset(tc.before, e.Range.Start)
			b, okEnd := protocol.Offset(tc.before, e.Range.End)
			if !ok || !okEnd || a > b || b > limit {
				t.Fatalf("invalid or overlapping edit %+v", e)
			}
			got = got[:a] + e.NewText + got[b:]
			limit = a
		}
		if got != tc.after || len(syntax.Format([]byte(got), grammar, "scala", opts)) != 0 {
			t.Errorf("got %q, want stable %q", got, tc.after)
		}
	}
}
