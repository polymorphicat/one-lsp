package syntax_test

import (
	"testing"

	"github.com/polymorphicat/one-lsp/internal/jvm"
	"github.com/polymorphicat/one-lsp/internal/protocol"
	"github.com/polymorphicat/one-lsp/internal/syntax"
)

func TestKotlinFormat(t *testing.T) {
	format := func(text string) []protocol.TextEdit {
		return syntax.Format([]byte(text), jvm.Grammar("test.kts"), "kotlin", syntax.FormatOptions{InsertSpaces: true, TabSize: 4})
	}
	for _, tc := range []struct{ in, out string }{
		{"fun f(x :String?=null) :String=x?:\"?:\"", "fun f(x: String? = null): String = x ?: \"?:\""},
		{"class A(val id:Int):Base()", "class A(val id: Int) : Base()"},
		{"val result=items.map{row->row?.name?:fallback(text=\"a:b\")}", "val result = items.map { row -> row?.name ?: fallback(text = \"a:b\") }"},
		{"val id = A::id // x:Int", "val id = A::id // x:Int"},
		{"@get:JvmName(\"read\") val x: String = \"x=1\"", "@get:JvmName(\"read\") val x: String = \"x=1\""},
	} {
		got, limit := tc.in, len(tc.in)
		edits := format(tc.in)
		for i := len(edits) - 1; i >= 0; i-- {
			e := edits[i]
			a, ok := protocol.Offset(tc.in, e.Range.Start)
			b, endOK := protocol.Offset(tc.in, e.Range.End)
			if !ok || !endOK || a > b || b > limit {
				t.Fatalf("invalid edit %+v", e)
			}
			got = got[:a] + e.NewText + got[b:]
			limit = a
		}
		if got != tc.out || len(format(got)) != 0 {
			t.Errorf("got %q, want stable %q", got, tc.out)
		}
	}
}
