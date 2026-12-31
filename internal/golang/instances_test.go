package golang

import (
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func TestGenericCallUsesItsOwnInstantiation(t *testing.T) {
	const decl = `package demo
func First[T any](items []T) T { return items[0] }
type Ticket int
`
	const code = `package demo
var x = First([]Ticket{1})
var y = First[string]([]string{"hello"})
`
	idx, uri := example(t, map[string]string{"go.mod": "module demo.dev\ngo 1.24", "api.go": decl, "use.go": code})
	use := uri("use.go")
	first := mark(t, code, "x = |First")
	second := mark(t, code, "y = |First")
	check := func(pos protocol.Position, typ string) {
		t.Helper()
		h := idx.Hover(use, pos)
		want := "func First(items []" + typ + ") " + typ + " // func[T any](items []T) T"
		if h == nil || !strings.Contains(h.Contents, want) {
			t.Fatalf("expected %q in %#v", want, h)
		}
	}
	check(first, "Ticket")
	check(second, "string")
	if got := idx.TypeDefinition(use, first); len(got) != 1 || got[0].Range.Start != mark(t, decl, "type |Ticket") {
		t.Fatal(got)
	}
	sig := idx.SignatureHelp(use, mark(t, code, "First(|[]Ticket")).(map[string]any)
	if got := sig["signatures"].([]any)[0].(map[string]any)["label"]; got != "First(items []Ticket) Ticket" {
		t.Fatal(got)
	}
	if refs := idx.References(use, first, true); len(refs) != 3 {
		t.Fatal("instantiations must still point at the generic declaration", refs)
	}
	changed := strings.ReplaceAll(code, "Ticket", "int")
	idx.Update(use, []byte(changed), true)
	check(first, "int")
	if got := idx.TypeDefinition(use, first); len(got) > 0 {
		t.Fatal("old instantiation survived edit", got)
	}
	if h := idx.Hover(uri("api.go"), mark(t, decl, "func |First")); h == nil || strings.Contains(h.Contents, " // ") {
		t.Fatal("declaration should have only its generic signature", h)
	}
}

func TestGenericImportDisplaysRelativeTypes(t *testing.T) {
	const code = `package demo
import "demo.dev/lib"
type Key string
var _ = lib.Store(Key("a"))
`
	idx, uri := example(t, map[string]string{
		"go.mod":     "module demo.dev\ngo 1.24",
		"lib/lib.go": "package lib\ntype Box[T any] struct{Value T}\nfunc Store[T any](v T) Box[T] { return Box[T]{v} }",
		"use.go":     code,
	})
	h := idx.Hover(uri("use.go"), mark(t, code, "lib.|Store"))
	if h == nil || !strings.Contains(h.Contents, "func Store(v Key) lib.Box[Key]") {
		t.Fatal(h)
	}
}

func TestGoMethodExpressionSignature(t *testing.T) {
	const source = `package demo
type Table[T any] struct{}
func (*Table[T]) Put(key string, value T) {}
type Store struct{ Table[int] }
func run(s *Store) {
	s.Put("a", 1)
	(*Store).Put(s, "b", 2)
	s.Put("c" /* key, not a delimiter */, 3)
	s.Put("d" /* , */, /* value, here */ 4)
}
`
	idx, uri := example(t, map[string]string{"go.mod": "module demo.dev\ngo 1.24", "store.go": source})
	u := uri("store.go")
	if report, problems := idx.Diagnostics(u); report.State != "checked" || len(problems) != 0 {
		t.Fatal(report, problems)
	}
	for _, tc := range []struct {
		cursor        string
		count, active int
	}{
		{`s.Put("a", |1)`, 2, 1},
		{`(*Store).Put(|s, "b"`, 3, 0},
		{`(*Store).Put(s, "b", |2)`, 3, 2},
		{`"c" /* key, not a delimiter */|, 3`, 2, 0},
		{`"d" /* , */, |/* value, here */`, 2, 1},
	} {
		t.Run(tc.cursor, func(t *testing.T) {
			result, ok := idx.SignatureHelp(u, mark(t, source, tc.cursor)).(map[string]any)
			if !ok {
				t.Fatal("missing signature")
			}
			signature := result["signatures"].([]any)[0].(map[string]any)
			params := signature["parameters"].([]map[string]string)
			if result["activeParameter"] != tc.active || len(params) != tc.count ||
				params[tc.count-2]["label"] != "key string" || params[tc.count-1]["label"] != "value int" ||
				tc.count == 3 && !strings.HasSuffix(params[0]["label"], "*Store") {
				t.Errorf("unexpected signature: %+v", result)
			}
		})
	}
}
