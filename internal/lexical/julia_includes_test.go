package lexical

import (
	"slices"
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/indexcache"
	"github.com/polymorphicat/one-lsp/internal/indexcache/sqlite"
	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func putJulia(t *testing.T, idx *Index, uri, code string) {
	t.Helper()
	if err := idx.Update(uri, []byte(code)); err != nil {
		t.Fatal(err)
	}
	if idx.Partial(uri) {
		t.Fatalf("%s: syntax problems %v", uri, idx.Problems(uri))
	}
}

func TestJuliaModuleSibling(t *testing.T) {
	const root = "file:///demo/"
	const caller = root + "views/show.jl"
	const helper = root + "model/labels.jl"
	const normal = `module Ink; include("model/labels.jl"); include("views/show.jl"); end`
	const reversed = `module Ink; include("views/show.jl"); include("model/labels.jl"); end`
	const delayed = "function Base.summary(io::IO, rows::Rows)\n    join(io, |labels(rows), \", \")\nend"
	for _, tc := range []struct {
		label, owner, body string
		match              bool
	}{
		{"qualified head", normal, delayed, true},
		{"short qualified head", normal, "Base.show(io, x) = |labels(x)", true},
		{"ordinary call", normal, "paint(x) = |labels(x)", true},
		{"top-level after include", normal, "|labels(1)", true},
		{"top-level before include", reversed, "|labels(1)", false},
		{"function before include", reversed, delayed, true},
		{"nested owner", `module Outer; module Ink; include("views/show.jl"); include("model/labels.jl"); end; end`, delayed, true},
		{"nested caller", normal, "module Other; f(x) = |labels(x); end", false},
		{"other receiver", normal, "f(x) = x.|labels(1)", false},
		{"missing owner", "", delayed, false},
		{"implicit main", `include("views/show.jl"); include("model/labels.jl")`, delayed, false},
		{"not included", `module Ink; include("model/labels.jl"); end`, delayed, false},
		{"other module", `module Ink; include("views/show.jl"); end; module Paper; include("model/labels.jl"); end`, delayed, false},
		{"same path in two modules", normal + `; module Paper; include("views/show.jl"); end`, delayed, false},
		{"same child twice", `module Ink; include("model/labels.jl"); include("views/show.jl"); include("views/./show.jl"); end`, delayed, false},
		{"same module declarations", `module Ink; include("views/show.jl"); include("model/labels.jl"); include("model/alt.jl"); end`, delayed, false},
		{"missing sibling", `module Ink; include("views/show.jl"); include("model/labels.jl"); include("missing.jl"); end`, delayed, false},
		{"cyclic include", `module Ink; include("views/show.jl"); include("model/labels.jl"); include("loop.jl"); end`, delayed, false},
		{"conditional include", `module Ink; if use; include("views/show.jl"); end; include("model/labels.jl"); end`, delayed, false},
		{"shadowed include", `module Ink; include(x)=0; include("views/show.jl"); include("model/labels.jl"); end`, delayed, false},
		{"owner imports a conflicting name", `module Ink; import External: labels; include("views/show.jl"); include("model/labels.jl"); end`, delayed, false},
		{"explicit external binding", normal, "using Other: labels; f(x) = |labels(x)", false},
		{"external alias", normal, "using Other: draw as labels; f(x) = |labels(x)", false},
		{"external path", normal, "import Other.labels; f(x) = |labels(x)", false},
		{"qualified head does not define bare name", normal, "Base.render(x) = x; |render(1)", false},
	} {
		t.Run(tc.label, func(t *testing.T) {
			idx := New(protocol.FilePath(root))
			putJulia(t, idx, helper, "function labels(x); x; end")
			putJulia(t, idx, root+"model/alt.jl", "labels(x) = -x")
			putJulia(t, idx, root+"loop.jl", `include("loop.jl")`)
			putJulia(t, idx, root+"owner.jl", tc.owner)
			before, after, _ := strings.Cut(tc.body, "|")
			putJulia(t, idx, caller, before+after)
			at := renamePosition(before)
			for _, got := range [][]protocol.Location{idx.Definition(caller, at), idx.JuliaImplementation(caller, at)} {
				if tc.match {
					if len(got) != 1 || got[0].URI != helper || got[0].Range.Start != renamePosition("function ") {
						t.Errorf("expected helper: %v", got)
					}
				} else if len(got) != 0 {
					t.Errorf("unexpected result %v", got)
				}
			}
		})
	}
}

func TestJuliaSiblingsCacheAndEdits(t *testing.T) {
	db, err := sqlite.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cache := indexcache.New(db)
	defer cache.Close()
	files := []struct{ name, text string }{
		{"owner.jl", `module Ink; include("lib/draw.jl"); include("views/show.jl"); end`},
		{"lib/draw.jl", "draw(v) = v"},
		{"views/show.jl", "Base.show(io, value) = draw(value)\nrun(draw) = draw(1)\nrender(v) = draw(v)"},
		{"unrelated.jl", "ignored(v) = draw(v)"},
	}
	original := New("/old")
	for i, f := range files {
		uri := "file:///old/" + f.name
		putJulia(t, original, uri, f.text)
		original.Save(uri, cache, indexcache.Key{byte(i + 1)})
	}
	cache.Flush()
	idx := New("/left", "/right")
	for _, root := range []string{"file:///left/", "file:///right/"} {
		for i := len(files) - 1; i >= 0; i-- {
			if !idx.Restore(root+files[i].name, cache, indexcache.Key{byte(i + 1)}) {
				t.Fatal("restore", files[i].name)
			}
		}
	}
	const root = "file:///left/"
	owner, def, caller := root+files[0].name, root+files[1].name, root+files[2].name
	show := renamePosition("Base.show(io, value) = ")
	render := protocol.Position{Line: 2, Character: 12}
	loc := func(at protocol.Position) protocol.Location {
		end := at
		end.Character += 4
		return protocol.Location{URI: caller, Range: protocol.Range{Start: at, End: end}}
	}
	want := []protocol.Location{loc(show), loc(render)}
	for _, pos := range []struct {
		uri string
		at  protocol.Position
	}{{def, protocol.Position{}}, {caller, show}} {
		if got := idx.References(t.Context(), pos.uri, pos.at, false); !slices.Equal(got, want) {
			t.Fatalf("sibling references %v, want %v", got, want)
		}
	}
	shadow := protocol.Position{Line: 1, Character: 12}
	if got := idx.Definition(caller, shadow); len(got) != 1 || got[0].URI != caller || got[0].Range.Start.Character != 4 {
		t.Fatalf("callback shadowed by sibling %v", got)
	}
	match := func(found bool, line uint32) {
		t.Helper()
		got := idx.Definition(caller, show)
		if !found && len(got) != 0 || found && (len(got) != 1 || got[0].URI != def || got[0].Range.Start.Line != line) {
			t.Fatalf("expected found=%v line=%d, got %v", found, line, got)
		}
	}
	match(true, 0)
	putJulia(t, idx, owner, `module Ink; include("views/show.jl"); end`)
	match(false, 0)
	putJulia(t, idx, owner, files[0].text)
	match(true, 0)
	putJulia(t, idx, def, "render(v) = v")
	match(false, 0)
	putJulia(t, idx, def, "\n"+files[1].text)
	match(true, 1)
	const competing = root + "competing.jl"
	putJulia(t, idx, competing, `module Other; include("views/show.jl"); end`)
	match(false, 0)
	idx.Remove(competing)
	match(true, 1)
	saved := idx.DiskFile(owner)
	idx.Remove(owner)
	match(false, 0)
	idx.Attach(original.DiskFile("file:///old/owner.jl"))
	match(false, 0)
	idx.Attach(saved)
	match(true, 1)
	if got := idx.Definition("file:///right/"+files[2].name, show); len(got) != 1 || got[0].URI != "file:///right/"+files[1].name {
		t.Fatalf("edits crossed a root %v", got)
	}
}

func TestJuliaRelativeIncludeParents(t *testing.T) {
	const (
		root   = "file:///project/"
		a      = root + "a.jl"
		b      = root + "other/b.jl"
		use    = root + "shared/u.jl"
		direct = `module A; f(x)=x; include("shared/u.jl"); end`
		upward = `module B; f(x)=-x; include("../shared/u.jl"); end`
	)
	at, decl := renamePosition("g(x)="), renamePosition("module A; ")
	for _, reverse := range []bool{false, true} {
		idx := New(protocol.FilePath(root))
		putJulia(t, idx, use, "g(x)=f(x)")
		want := func(owner string) {
			t.Helper()
			if path := idx.JuliaOwner(protocol.FilePath(use)); path != protocol.FilePath(owner) {
				t.Fatalf("owner %q, want %q", path, owner)
			}
			for _, find := range []func(string, protocol.Position) []protocol.Location{
				idx.Definition, idx.Declaration, idx.JuliaImplementation,
			} {
				got := find(use, at)
				if owner == "" && len(got) != 0 || owner != "" && (len(got) != 1 || got[0].URI != owner || got[0].Range.Start != decl) {
					t.Fatalf("reverse=%t, want %q, got %v", reverse, owner, got)
				}
			}
			for _, uri := range []string{a, b} {
				got := idx.References(t.Context(), uri, decl, false)
				if uri == owner && (len(got) != 1 || got[0].URI != use || got[0].Range.Start != at) || uri != owner && len(got) != 0 {
					t.Fatalf("references of %q with owner %q: %v", uri, owner, got)
				}
			}
		}
		if reverse {
			putJulia(t, idx, b, upward)
			want(b)
			putJulia(t, idx, a, direct)
		} else {
			putJulia(t, idx, a, direct)
			want(a)
			putJulia(t, idx, b, upward)
		}
		want("")
		putJulia(t, idx, b, `module B; f(x)=-x; end`)
		want(a)
		putJulia(t, idx, b, upward)
		want("")
		idx.Remove(a)
		want(b)
		// Once "other" is registered separately, its relative edge cannot
		// claim an existing file in the surrounding workspace.
		idx.AddRoot(protocol.FilePath(root + "other"))
		want("")
		putJulia(t, idx, a, direct)
		want(a)
	}
}
