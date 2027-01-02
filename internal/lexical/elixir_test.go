package lexical

import (
	"slices"
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func elixirAt(t *testing.T, source, marked string) protocol.Position {
	t.Helper()
	left, right, ok := strings.Cut(marked, "§")
	before, _, found := strings.Cut(source, left+right)
	if !ok || !found || strings.Count(source, left+right) != 1 {
		t.Fatalf("invalid or ambiguous site %q", marked)
	}
	return renamePosition(before + left)
}

func TestElixirQualifiedArityAndReferences(t *testing.T) {
	const api = "file:///src/lib/colors.ex"
	const app = "file:///src/run.exs"
	const other = "file:///src/lib/other.ex"
	files := map[string]string{
		api: `defmodule Palette.Pen do
  def draw(v), do: adjust(v)
  def draw(v, offset), do: adjust(v) + offset
  def name, do: :pen
  defp adjust(v), do: v + 1
end`,
		other: `defmodule Other.Pen do
  def draw(v), do: v
end`,
		app: `alias Palette.Pen, as: P
defmodule Client do
  def run(x) do
    P.draw(x)
    x |> P.draw(2)
    &P.draw/1
    P.name
    alias Other.Pen, as: P
    P.draw(:new)
  end
  def second(x), do: P.draw(x + 1)
  def local(x), do: draw(x)
  def dynamic(mod), do: mod.draw(1)
  def hidden(x), do: P.adjust(x)
  def bad, do: P.draw()
end
Palette.Pen.draw(4)
alias Palette.{Pen, Box}
Pen.draw(5)
`,
	}
	files["file:///other/duplicate.ex"] = files[api]
	for _, cached := range []bool{false, true} {
		idx := namespaceProject(t, files, cached)
		at := func(uri, marked string) protocol.Position { return elixirAt(t, files[uri], marked) }
		for _, tc := range []struct{ source, use, to, decl string }{
			{app, "alias §Palette.Pen, as:", api, "defmodule §Palette.Pen"},
			{app, "§P.draw(x)\n", api, "defmodule §Palette.Pen"},
			{app, "P.§draw(x)\n", api, "def §draw(v),"},
			{app, "P.§draw(2)", api, "def §draw(v, offset)"},
			{app, "&P.§draw/1", api, "def §draw(v),"},
			{app, "P.§name", api, "def §name,"},
			{app, "P.§draw(:new)", other, "def §draw(v)"},
			{app, "P.§draw(x + 1)", api, "def §draw(v),"},
			{app, "Palette.Pen.§draw", api, "def §draw(v),"},
			{app, "Pen.§draw(5)", api, "def §draw(v),"},
			{app, "§mod.draw", app, "dynamic(§mod)"},
			{api, "do: §adjust(v)\n", api, "defp §adjust"},
			{app, "mod.§draw", "", ""},
			{app, "do: §draw(x)", "", ""},
			{app, "P.§adjust", "", ""},
			{app, "P.§draw()", "", ""},
		} {
			got := idx.Definition(tc.source, at(tc.source, tc.use))
			if tc.to == "" {
				if len(got) != 0 {
					t.Errorf("cached=%v unexpected definition for %q: %+v", cached, tc.use, got)
				}
				continue
			}
			if len(got) != 1 || got[0].URI != tc.to || got[0].Range.Start != at(tc.to, tc.decl) {
				t.Errorf("cached=%v %q got %+v, want %s %q", cached, tc.use, got, tc.to, tc.decl)
			}
		}
		refs := idx.References(t.Context(), api, at(api, "def §draw(v),"), false)
		want := []string{"P.§draw(x)\n", "&P.§draw/1", "P.§draw(x + 1)", "Palette.Pen.§draw", "Pen.§draw(5)"}
		if len(refs) != len(want) {
			t.Fatalf("cached=%v draw/1 references: %+v", cached, refs)
		}
		for i, mark := range want {
			if refs[i].URI != app || refs[i].Range.Start != at(app, mark) {
				t.Errorf("reference %d got %+v, want %q", i, refs[i], mark)
			}
		}
		p := at(app, "P.§draw(2)")
		if idx.ScopeAt(protocol.FilePath(app), p) != Namespace || idx.LookupName(protocol.FilePath(app), p) != "Pen" {
			t.Fatal("lost the required module spelling")
		}
		const duplicate = "file:///src/duplicate.ex"
		if err := idx.Update(duplicate, []byte("defmodule Palette.Pen do\n  def other, do: 1\nend")); err != nil {
			t.Fatal(err)
		}
		if got := idx.Definition(app, p); len(got) != 0 {
			t.Fatal("ambiguous module", got)
		}
		idx.Remove(duplicate)
		if got := idx.Definition(app, p); len(got) != 1 || got[0].URI != api {
			t.Fatal("removing duplicate", got)
		}
		idx.Remove(api)
		if got := idx.Definition(app, p); len(got) != 0 {
			t.Fatal("stale or escaped root", got)
		}
	}
}

func TestElixirBindings(t *testing.T) {
	const uri = "file:///src/main.ex"
	for _, tc := range []struct{ name, code string }{
		{"guard", `def f(¤n) when is_integer(§n), do: n`},
		{"interpolation UTF16", `def f(¤n), do: "🌈 #{§n}"`},
		{"argument pattern", `def f(%{id: ¤x} = row), do: {row, §x}`},
		{"repeated variable", `def f(¤x, §x), do: x`},
		{"read before rebind", `def f(¤x) do x = §x + 1; x end`},
		{"read after rebind", `def f(x) do ¤x = x + 1; §x end`},
		{"tuple list pattern", `def f(rows) do {:ok, [¤x | _]} = rows; §x end`},
		{"pin reads prior value", `def f(¤x) do {x, ^§x} = {1,2}; x end`},
		{"closure", `def f(¤x), do: fn y -> y + §x end`},
		{"shadowing", `def f(x), do: fn ¤x -> §x end`},
		{"closure does not leak", `def f(¤x) do fn x -> x end; §x end`},
		{"guarded clause", `def f(x) do case x do {:ok, ¤v} when §v > 0 -> v end end`},
		{"clauses are independent", `def f(x) do case x do {:ok, v} -> v; _ -> §v end end`},
		{"cond tests read variables", `def f(¤x) do cond do §x -> :yes; true -> :no end end`},
		{"else cannot see then", `def f(¤x) do if x do x = 1; x else §x end end`},
		{"generator", `def f(xs), do: for {_, ¤v} <- xs, do: §v`},
		{"with", `def f(x) do with {:ok, ¤y} <- x do §y end end`},
		{"with else", `def f(¤x) do with {:ok,x} <- x do x else _ -> §x end end`},
		{"module values do not enter defs", `x = 1; def f, do: §x`},
		{"different function", `def f(x), do: x; def g, do: §x`},
		{"forward private", `def f(x), do: §g(x); defp ¤g(x), do: x`},
		{"recursive", `def ¤f(x), do: §f(x-1)`},
		{"explicit call", `def f(g), do: §g(); defp ¤g, do: 1`},
		{"variable before zero arity", `def f(¤g), do: §g; defp g, do: 1`},
		{"anonymous invocation", `def f(¤g), do: §g.(); defp g, do: 1`},
		{"zero arity", `def f, do: §g; defp ¤g, do: 1`},
		{"local capture", `def f, do: &§g/2; defp ¤g(x,y), do: x+y`},
		{"local pipeline", `def f(x), do: x |> §g(); defp ¤g(x), do: x`},
		{"keyword list counts once", `def f, do: §g(1, a: 1, b: 2); defp ¤g(x,opts), do: {x,opts}`},
		{"without parentheses", `defp ¤g x, do: x; def f(x), do: §g x`},
		{"nested module", `defmodule Child do def ¤go, do: 1 end; def f, do: Child.§go()`},
		{"current module", `def f, do: __MODULE__.§go(); def ¤go, do: 1`},
		{"private is not remote", `def f, do: __MODULE__.§go(); defp go, do: 1`},
		{"quoted syntax", `def f, do: quote(do: §g()); def g, do: 1`},
		{"wrong arity", `def f, do: §g(1); defp g(x,y), do: x+y`},
		{"ambiguous defaults", `def f, do: §g(1); def g(x), do: x; def g(x,y \\ 1), do: x+y`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clean := strings.NewReplacer("§", "", "¤", "")
			marked := "defmodule Demo do\n  " + tc.code + "\nend"
			idx := namespaceProject(t, map[string]string{uri: clean.Replace(marked)}, false)
			pos := func(tag string) protocol.Position {
				prefix, _, _ := strings.Cut(marked, tag)
				return renamePosition(clean.Replace(prefix))
			}
			got := idx.Definition(uri, pos("§"))
			if !strings.Contains(marked, "¤") {
				if len(got) != 0 {
					t.Fatalf("unexpected jump %+v", got)
				}
				return
			}
			if len(got) != 1 || got[0].URI != uri || got[0].Range.Start != pos("¤") {
				t.Fatalf("want %+v, got %+v", pos("¤"), got)
			}
			refs := idx.References(t.Context(), uri, pos("¤"), false)
			if !slices.ContainsFunc(refs, func(loc protocol.Location) bool { return loc.URI == uri && loc.Range.Start == pos("§") }) {
				t.Fatal("missing reverse reference", refs)
			}
		})
	}
}

func TestElixirDefaultHeadAndImplementations(t *testing.T) {
	const lib = "file:///src/lib.ex"
	const caller = "file:///src/main.exs"
	const choices = `defmodule Quiz do
  def pick(items, fallback \\ nil)
  def pick([item | _], _), do: item
  def pick([], fallback), do: fallback
  def pick, do: :other
end`
	const calls = `Quiz.pick([1])
Quiz.pick([], 2)
Quiz.pick()`
	for _, cached := range []bool{false, true} {
		idx := namespaceProject(t, map[string]string{lib: choices, caller: calls}, cached)
		for _, site := range []string{"Quiz.§pick([1])", "Quiz.§pick([], 2)"} {
			at := elixirAt(t, calls, site)
			got := idx.Declaration(caller, at)
			if len(got) != 1 || got[0].URI != lib || got[0].Range.Start != elixirAt(t, choices, "def §pick(items") {
				t.Fatalf("missing default head: %+v", got)
			}
			bodies := idx.ElixirImplementation(caller, at)
			if len(bodies) != 2 || bodies[0].URI != lib || bodies[1].URI != lib ||
				bodies[0].Range.Start != elixirAt(t, choices, "def §pick([item") || bodies[1].Range.Start != elixirAt(t, choices, "def §pick([]") {
				t.Fatalf("cached=%v pick/2 clauses: %+v", cached, bodies)
			}
		}
		if got := idx.ElixirImplementation(lib, elixirAt(t, choices, "do: §item")); len(got) != 0 {
			t.Fatal("variable implementation", got)
		}
		if got := idx.ElixirImplementation(caller, elixirAt(t, calls, "Quiz.§pick()")); len(got) != 1 || got[0].Range.Start != elixirAt(t, choices, "def §pick,") {
			t.Fatal("pick/0", got)
		}
	}
}

func TestElixirCompletions(t *testing.T) {
	const caller = "file:///src/main.ex"
	const src = `defmodule Example do
  alias Palette.Pen, as: Brush
  def run(tone) do
    total = 1
    to
    tomorrow = 2
    Brush.dr
  end
  defp touch, do: :ok
end`
	idx := namespaceProject(t, map[string]string{
		caller: src,
		"file:///src/lib.ex": `defmodule Palette.Pen do
  def draw(x), do: x
  def draw(x, y), do: x+y
  defp drop(x), do: x
end`,
		"file:///src/other.ex": `defmodule Other.Pen do
  def drift(x), do: x
end`,
	}, false)
	for _, tc := range []struct {
		mark string
		want []string
	}{
		{"    to§\n", []string{"tone", "total", "touch"}},
		{"Brush.dr§", []string{"draw"}},
	} {
		got := idx.Complete(caller, src, elixirAt(t, src, tc.mark))
		var labels []string
		for _, item := range got {
			labels = append(labels, item.Label)
		}
		if !slices.Equal(labels, tc.want) {
			t.Errorf("%s got %q, want %q", tc.mark, labels, tc.want)
		}
	}
}

func TestElixirRejectsInvalidSyntax(t *testing.T) {
	for _, name := range []string{"lib.ex", "run.exs"} {
		if Language(name) != "elixir" || Family(name) != "elixir" || !NeedsNamespace(name) {
			t.Fatalf("unregistered Elixir source %q", name)
		}
		idx := New("/src")
		uri := "file:///src/" + name
		if err := idx.Update(uri, []byte("defmodule Demo do\n  def broken(")); err != nil {
			t.Fatal(err)
		}
		if !idx.Partial(uri) || len(idx.Problems(uri)) == 0 {
			t.Fatalf("missing syntax problem for %s", name)
		}
	}
}

func TestElixirSameLineLocalHeadAndRemoteCall(t *testing.T) {
	const caller = "file:///src/lib/parser.ex"
	const lib = "file:///src/lib/reader.ex"
	const code = "defmodule Parser do\n  defp read(nil, conn, opts), do: Reader.read(conn, opts)\n  defp read(fun, conn, opts), do: fun.(conn, opts)\nend"
	const source = "defmodule Reader do\n  def read(conn, _opts), do: conn\nend"
	at := elixirAt(t, code, "defp §read(nil")
	body := elixirAt(t, code, "Reader.§read")
	decl := elixirAt(t, source, "def §read")
	for _, cached := range []bool{false, true} {
		idx := namespaceProject(t, map[string]string{caller: code, lib: source}, cached)
		heads := idx.ElixirImplementation(caller, at)
		if len(heads) != 2 || heads[0].Range.Start != at || heads[1].Range.Start.Line != 2 {
			t.Errorf("lost local clauses: %v", heads)
		}
		calls := idx.Definition(caller, body)
		if len(calls) != 1 || calls[0].URI != lib || calls[0].Range.Start != decl || !slices.Equal(idx.ElixirImplementation(caller, body), calls) {
			t.Errorf("remote call on the same line: %v", calls)
		}
		if err := idx.Update(caller, []byte(strings.Replace(code, "Reader.read", "Reader.none", 1))); err != nil {
			t.Fatal(err)
		}
		if got := idx.Definition(caller, body); len(got) != 0 {
			t.Errorf("changed remote call: %v", got)
		}
	}
}
