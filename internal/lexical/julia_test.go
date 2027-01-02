package lexical

import (
	"slices"
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func TestJuliaBindings(t *testing.T) {
	const uri = "file:///demo/app.jl"
	for _, tc := range []struct{ title, code string }{
		{"short method", "¤twice(x) = x + x; §twice(2)"},
		{"typed method", "function f(¤num::Int)::Int; return §num; end"},
		{"parametric method", "f(x::§T) where {¤T <: Number} = x"},
		{"default argument", "f(¤x; y=§x) = y"},
		{"later parameter", "¤x = 2; f(y=§x, x=3) = y"},
		{"varargs", "f(¤args...) = length(§args)"},
		{"recursive", "¤walk(x) = x > 0 ? §walk(x - 1) : 0"},
		{"delayed reference", "f(x) = §later(x); ¤later(x) = x"},
		{"top level order", "§later(1); later(x) = x"},
		{"assignment", "function f(x); ¤out = x; return §out; end"},
		{"reassignment", "function f(¤x); §x = 2; return x; end"},
		{"tuple", "function f(xs); ¤x, y = xs; return §x; end"},
		{"shadow global", "x = 0; function f(); ¤x = 1; return §x; end"},
		{"local declaration", "x = 0; function f(); local ¤x; §x = 1; end"},
		{"global declaration", "¤x = 0; function f(); global x; §x = 1; end"},
		{"local callback", "step(x) = 1; f(¤step) = §step(2)"},
		{"parameter isolation", "f(x) = x; g() = §x"},
		{"closure capture", "function f(¤x); g(y) = §x + y; g(3); end"},
		{"closure shadow", "function f(x); g(¤x) = §x + 1; g(3); end"},
		{"arrow", "f(x) = map(¤x -> §x + 1, x)"},
		{"do clause", "f(xs) = map(xs) do ¤x; §x + 1; end"},
		{"let initializer", "f(¤x) = let x = §x; x; end"},
		{"let body", "f(x) = let ¤x = x; §x; end"},
		{"let capture", "function f(¤x); let y = 1; §x = y; end; end"},
		{"for range", "function f(¤x); for x in §x; println(x); end; end"},
		{"for body", "function f(x); for ¤x in x; println(§x); end; end"},
		{"comprehension", "f(x) = [§x + 1 for ¤x in x]"},
		{"catch", "f(err) = try; g(); catch ¤err; println(§err); end"},
		{"keyword label", "f(x) = g(; §x=x)"},
		{"keyword value", "f(¤x) = g(; x=§x)"},
		{"named tuple", "f(x) = (; §x=2)"},
		{"object field", "f(x, obj) = obj.§x"},
		{"field receiver", "f(¤obj) = §obj.x"},
		{"type argument", "struct ¤Pen; x::Int; end; f(p::§Pen) = p"},
		{"type shadow", "struct ¤Pen; x::Int; end; f(Pen::§Pen) = Pen"},
		{"argument shadows type", "struct Pen; x::Int; end; f(¤Pen::Pen) = §Pen"},
		{"generic type", "struct Pen{¤T}; field::§T; end"},
		{"field declaration", "x = 1; struct Pen; §x::Int; end"},
		{"module member", "module Ink; ¤draw(x) = x; end; Ink.§draw(2)"},
		{"nested module", "module Ink; module Tools; ¤draw(x) = x; end; end; Ink.Tools.§draw(2)"},
		{"computed receiver", "module Ink; draw(x) = x; end; getobj().§draw(2)"},
		{"module export", "module Ink; export §draw; ¤draw(x) = x; end"},
		{"independent globals", "x = 1; module Ink; f() = §x; end"},
		{"hidden by module", "module Ink; draw(x) = x; end; §draw(2)"},
		{"shadowed module", "module Ink; draw(x) = x; end; f(Ink) = Ink.§draw(2)"},
		{"multiple methods", "f(x::Int) = 0; f(x::String) = 1; §f(1)"},
		{"utf16", "text = \"🖋\"; ¤δ = 1; println(§δ)"},
		{"interpolation", "f(¤value) = \"hello $§value\""},
		{"literal", "x = 1; \"§x\""},
		{"quoted symbol", "x = 1; :§x"},
		{"quote", "x = 1; quote §x end"},
		{"macro", "x = 1; @eval §x = 2"},
		{"comment", "x = 1 # §x"},
	} {
		t.Run(tc.title, func(t *testing.T) {
			idx := New()
			clean := strings.NewReplacer("§", "", "¤", "").Replace
			if err := idx.Update(uri, []byte(clean(tc.code))); err != nil {
				t.Fatal(err)
			}
			if idx.Partial(uri) {
				t.Fatalf("syntax problems: %v", idx.Problems(uri))
			}
			before, _, _ := strings.Cut(tc.code, "§")
			at := renamePosition(clean(before))
			got := idx.Definition(uri, at)
			head, _, positive := strings.Cut(tc.code, "¤")
			if !positive {
				if len(got) != 0 {
					t.Fatalf("unexpected target %v", got)
				}
				return
			}
			want := renamePosition(clean(head))
			if len(got) != 1 || got[0].URI != uri || got[0].Range.Start != want {
				t.Fatalf("want %v, got %v", want, got)
			}
			refs := idx.References(t.Context(), uri, want, false)
			if !slices.ContainsFunc(refs, func(loc protocol.Location) bool {
				return loc.URI == uri && loc.Range.Start == at
			}) {
				t.Fatalf("missing use at %v in %v", at, refs)
			}
		})
	}
}

func TestJuliaIncludes(t *testing.T) {
	const root = "file:///demo/"
	const uri = root + "app.jl"
	idx := New(protocol.FilePath(root), protocol.FilePath("file:///other/"))
	for path, code := range map[string]string{
		root + "lib/ink.jl":    "module Ink; export draw; draw(x) = x; wipe(x) = 0; end",
		root + "lib/brush.jl":  "module Brush; export draw; draw(x) = -x; end",
		root + "lib/tools.jl":  "module Tools; export draw; include(\"impl.jl\"); end",
		root + "lib/impl.jl":   "draw(x) = x + 2",
		root + "other.jl":      "draw(x) = -x",
		root + "noise.jl":      "module Ink; wipe(x) = 2; end",
		root + "wrapper.jl":    "include(\"lib/ink.jl\")",
		root + "cycle.jl":      "include(\"cycle.jl\")",
		root + "overloads.jl":  "draw(x::Int) = x; draw(x::String) = 1",
		"file:///other/ext.jl": "draw(x) = x + 10",
	} {
		if err := idx.Update(path, []byte(code)); err != nil {
			t.Fatal(err)
		}
		if idx.Partial(path) {
			t.Fatalf("%s: %v", path, idx.Problems(path))
		}
	}
	for _, tc := range []struct{ code, want string }{
		{`include("lib/ink.jl"); Ink.§draw(2)`, "lib/ink.jl"},
		{`include("lib/ink.jl"); §Ink.draw(2)`, "lib/ink.jl"},
		{`include("lib/ink.jl"); Ink.§wipe(2)`, "lib/ink.jl"},
		{`include("lib/ink.jl"); import .Ink; §draw(2)`, ""},
		{`include("lib/ink.jl"); using .Ink; §draw(2)`, "lib/ink.jl"},
		{`include("lib/ink.jl"); §draw(2); using .Ink`, ""},
		{`include("lib/ink.jl"); §draw(2); import .Ink: draw`, ""},
		{`include("lib/ink.jl"); using .Ink; §wipe(2)`, ""},
		{`include("lib/ink.jl"); using .Ink: wipe; §wipe(2)`, "lib/ink.jl"},
		{`include("lib/ink.jl"); import .Ink: draw as paint; §paint(2)`, "lib/ink.jl"},
		{`include("lib/ink.jl"); import .Ink as I; I.§draw(2)`, "lib/ink.jl"},
		{`include("lib/ink.jl"); import .Ink.draw; §draw(2)`, "lib/ink.jl"},
		{`include("lib/ink.jl"); include("lib/brush.jl"); Ink.§draw(2)`, "lib/ink.jl"},
		{`include("lib/ink.jl"); include("lib/brush.jl"); using .Ink, .Brush; §draw(2)`, ""},
		{`include("lib/ink.jl"); include("noise.jl"); Ink.§draw(2)`, ""},
		{`include("lib/ink.jl"); f(Ink) = Ink.§draw(2)`, ""},
		{`include("lib/ink.jl"); §draw(2)`, ""},
		{`include("lib/ink.jl"); Unknown.§draw(2)`, ""},
		{`include("lib/impl.jl"); §draw(2)`, "lib/impl.jl"},
		{`include("lib/impl.jl"); include("other.jl"); §draw(2)`, ""},
		{`include("lib/impl.jl"); §draw(2); include("other.jl")`, "lib/impl.jl"},
		{`include("lib/impl.jl"); include("cycle.jl"); §draw(2)`, ""},
		{`include("wrapper.jl"); Ink.§draw(2)`, "lib/ink.jl"},
		{`include("lib/tools.jl"); Tools.§draw(2)`, "lib/impl.jl"},
		{`module Ink; include("lib/tools.jl"); end; Ink.Tools.§draw(2)`, "lib/impl.jl"},
		{`include("lib/tools.jl"); using .Tools; §draw(2)`, "lib/impl.jl"},
		{`module Tools; include("lib/impl.jl"); f() = §draw(2); end`, "lib/impl.jl"},
		{`module Tools; include("lib/impl.jl"); end; §draw(2)`, ""},
		{`include("overloads.jl"); §draw(2)`, ""},
		{`include("missing.jl"); §draw(2)`, ""},
		{`include("../other/ext.jl"); §draw(2)`, ""},
		{`include("/demo/lib/impl.jl"); §draw(2)`, ""},
		{`include("lib/$file.jl"); §draw(2)`, ""},
		{`include(joinpath("lib", "impl.jl")); §draw(2)`, ""},
		{`include = read; include("lib/impl.jl"); §draw(2)`, ""},
		{`if true; include("lib/impl.jl"); end; §draw(2)`, ""},
		{`f() = include("lib/impl.jl"); §draw(2)`, ""},
		{`§draw(2); include("lib/impl.jl")`, ""},
		{`using Ink: draw; §draw(2)`, ""},
		{`using .Ink: draw; §draw(2)`, ""},
	} {
		before, after, _ := strings.Cut(tc.code, "§")
		if err := idx.Update(uri, []byte(before+after)); err != nil {
			t.Fatal(err)
		}
		if idx.Partial(uri) {
			t.Errorf("%s: syntax problems %v", tc.code, idx.Problems(uri))
		}
		got := idx.Definition(uri, renamePosition(before))
		if tc.want == "" && len(got) > 0 || tc.want != "" && (len(got) != 1 || got[0].URI != root+tc.want) {
			t.Errorf("%s: want %q, got %v", tc.code, tc.want, got)
		}
	}
}

func TestJuliaEditAndColdReferences(t *testing.T) {
	const root = "file:///demo/"
	const main, lib, impl = root + "app.jl", root + "lib/tools.jl", root + "lib/draw.jl"
	const caller = "include(\"lib/tools.jl\")\npaint(x) = Tools.draw(x)\ng(Tools) = Tools.draw(1)\nTools.draw(4)"
	src := map[string]string{
		main:              caller,
		lib:               "module Tools\nexport draw\ninclude(\"draw.jl\")\nend",
		impl:              "draw(x) = x + 2",
		root + "noise.jl": "draw(x) = 1",
	}
	idx := New(protocol.FilePath(root))
	path := protocol.FilePath(main)
	idx.SetManifest(func(p string) bool { _, ok := src[protocol.FileURI(p)]; return ok })
	put := func(uri, text string) {
		t.Helper()
		if err := idx.Update(uri, []byte(text)); err != nil {
			t.Fatal(err)
		}
	}
	put(main, caller)
	at := renamePosition("include(\"lib/tools.jl\")\npaint(x) = Tools.")
	if idx.ScopeAt(path, at) != Imports || !idx.UsesInclude(path, "draw") || idx.LookupName(path, at) != "draw" {
		t.Fatal("missing cold caller evidence")
	}
	loaded := map[string]bool{}
	got := idx.FollowImport(path, at, func(p string) {
		uri := protocol.FileURI(p)
		if !loaded[uri] {
			put(uri, src[uri])
			loaded[uri] = true
		}
	})
	if got.URI != impl || got.Range.Start != (protocol.Position{}) || len(loaded) != 2 {
		t.Fatalf("cold module resolution: %v via %v", got, loaded)
	}
	if got := idx.Definition(main, protocol.Position{Character: 10}); len(got) != 1 ||
		got[0].URI != lib || got[0].Range != (protocol.Range{}) {
		t.Fatalf("file jump: %v", got)
	}
	if got := idx.JuliaImplementation(main, at); len(got) != 1 || got[0].URI != impl {
		t.Fatalf("implementation: %v", got)
	}
	if got := idx.JuliaImplementation(main, protocol.Position{Line: 1, Character: 6}); len(got) != 0 {
		t.Fatalf("parameter implementation: %v", got)
	}
	put(root+"noise.jl", src[root+"noise.jl"])
	want := []protocol.Location{
		{URI: main, Range: protocol.Range{Start: at, End: protocol.Position{Line: 1, Character: 21}}},
		{URI: main, Range: protocol.Range{Start: protocol.Position{Line: 3, Character: 6}, End: protocol.Position{Line: 3, Character: 10}}},
		{URI: lib, Range: protocol.Range{Start: protocol.Position{Line: 1, Character: 7}, End: protocol.Position{Line: 1, Character: 11}}},
	}
	if refs := idx.References(t.Context(), impl, protocol.Position{}, false); !slices.Equal(refs, want) {
		t.Fatalf("references: got %v, want %v", refs, want)
	}
	put(impl, "wipe(x) = 0")
	if got := idx.Definition(main, at); len(got) != 0 {
		t.Fatalf("stale target after rename: %v", got)
	}
	put(impl, "\n"+src[impl])
	if got := idx.Definition(main, at); len(got) != 1 || got[0].Range.Start.Line != 1 {
		t.Fatalf("target did not move after edit: %v", got)
	}
	idx.Remove(lib)
	if got := idx.Definition(main, at); len(got) != 0 {
		t.Fatalf("stale target after include removed: %v", got)
	}
}
