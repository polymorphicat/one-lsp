package server

import (
	"fmt"
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func TestJuliaSiblingDemand(t *testing.T) {
	for _, method := range []string{"definition", "declaration", "implementation", "references"} {
		t.Run(method, func(t *testing.T) {
			q := newLexicalDemandTest(t)
			path, idx := q.path, q.syntax
			module := path("src/Ink.jl")
			caller := path("src/views/show.jl")
			provider := path("src/lib/impl.jl")
			q.add(module, `module Ink; include("views/show.jl"); include("lib/impl.jl"); end`)
			q.add(caller, "Base.show(x) = draw(x)")
			q.add(provider, "draw(x) = x")
			q.add(path("src/noise.jl"), "other(x) = x")
			idx.AddRoot(path("examples"))
			for i := 0; i < 40; i++ {
				q.add(path(fmt.Sprintf("examples/%d.jl", i)), "unused(x) = x")
			}
			at := protocol.Position{Character: 15}
			if method == "references" {
				q.prepareSnapshot("textDocument/references", provider, protocol.Position{})
				got := idx.References(t.Context(), fileURI(provider), protocol.Position{}, false)
				if len(got) != 1 || got[0].URI != fileURI(caller) || got[0].Range.Start != at {
					t.Fatalf("cold callers %v", got)
				}
			} else {
				q.prepareSnapshot("textDocument/"+method, caller, at)
				resolve := idx.Definition
				switch method {
				case "declaration":
					resolve = idx.Declaration
				case "implementation":
					resolve = idx.JuliaImplementation
				}
				def := resolve(fileURI(caller), at)
				if len(def) != 1 || def[0].URI != fileURI(provider) || def[0].Range.Start != (protocol.Position{}) {
					t.Fatalf("cold target %v", def)
				}
				if q.peeks[path("examples/0.jl")] {
					t.Fatal("inspected a different workspace root")
				}
			}
			if idx.FileCount() != 3 || !q.pending(path("src/noise.jl")) {
				t.Fatalf("loaded %d files for a three-file module", idx.FileCount())
			}

			// An overlay changing the owner replaces the disk include graph.
			q.apply(module, `module Ink; include("views/show.jl"); end`)
			q.dependencies(caller, at)
			if got := idx.Definition(fileURI(caller), at); len(got) != 0 {
				t.Fatalf("stale target %v", got)
			}
			q.apply(module, q.disk[module])
			q.dependencies(caller, at)
			if got := idx.Definition(fileURI(caller), at); len(got) != 1 || got[0].URI != fileURI(provider) {
				t.Fatalf("restored target %v", got)
			}
			q.add(path("src/Other.jl"), `module Other; include("views/show.jl"); end`)
			q.dependencies(caller, at)
			if got := idx.Definition(fileURI(caller), at); len(got) != 0 {
				t.Fatalf("ignored new conflicting owner %v", got)
			}
		})
	}
}

func TestJuliaRelativeParentDemand(t *testing.T) {
	for _, tc := range []struct {
		name             string
		direct, separate bool
		want             string
	}{
		{"upward only", false, false, "other/b.jl"},
		{"competing", true, false, ""},
		{"other root cannot claim", false, true, ""},
		{"other root cannot mask", true, true, "a.jl"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			q := newLexicalDemandTest(t)
			b, use := q.path("other/b.jl"), q.path("shared/u.jl")
			if tc.separate {
				q.syntax.AddRoot(q.path("other"))
			}
			if tc.direct {
				q.add(q.path("a.jl"), `module A; f(x)=x; include("shared/u.jl"); end`)
			}
			q.add(b, `module B; f(x)=-x; include("../shared/u.jl"); end`)
			q.add(use, "g(x)=f(x)")
			q.add(q.path("unrelated/cache.jl"), "nothing")
			at := protocol.Position{Character: 5}
			q.prepareSnapshot("textDocument/definition", use, at)
			got := q.syntax.Definition(fileURI(use), at)
			if tc.want == "" && len(got) != 0 || tc.want != "" && (len(got) != 1 || got[0].URI != fileURI(q.path(tc.want))) {
				t.Fatalf("want %q, got %v", tc.want, got)
			}
			if tc.separate && (q.peeks[b] || !q.pending(b)) {
				t.Fatal("read an owner outside this root")
			}
			if !q.pending(q.path("unrelated/cache.jl")) {
				t.Fatal("parsed a file without any include")
			}
		})
	}
}

func TestJuliaOwnerScanOnceAcrossCallers(t *testing.T) {
	const count = 20
	q := newLexicalDemandTest(t)
	var module strings.Builder
	module.WriteString(`module A; include("lib/impl.jl"); `)
	for i := range count {
		name := fmt.Sprintf("views/use%d.jl", i)
		fmt.Fprintf(&module, "include(%q); ", name)
		q.add(q.path(name), fmt.Sprintf("render%d(x) = paint(x)", i))
		q.add(q.path(fmt.Sprintf("views/noise%d.jl", i)), "nothing")
	}
	module.WriteString("end")
	q.add(q.path("a.jl"), module.String())
	def := q.path("lib/impl.jl")
	q.add(def, "paint(x) = x")
	other := q.path("other/b.jl")
	q.add(other, "module B; end")
	reads, peek := map[string]int{}, q.peek
	q.peek = func(p string) ([]byte, error) {
		reads[p]++
		return peek(p)
	}
	refs := func(want int) {
		t.Helper()
		q.prepareSnapshot("textDocument/references", def, protocol.Position{})
		got := q.syntax.References(t.Context(), fileURI(def), protocol.Position{}, false)
		if len(got) != want {
			t.Fatalf("want %d callers, got %v", want, got)
		}
	}
	refs(count)
	if q.syntax.FileCount() != count+2 {
		t.Fatalf("expected exactly the module, implementation and uses, got %d", q.syntax.FileCount())
	}
	for i := range count {
		q.dependencies(q.path(fmt.Sprintf("views/use%d.jl", i)), protocol.Position{Character: uint32(len(fmt.Sprintf("render%d(x) = ", i)))})
	}
	for path, n := range reads {
		if n != 1 {
			t.Fatalf("read %s %d times for %d callers", path, n, count)
		}
	}
	if reads[other] != 1 || !q.pending(other) {
		t.Fatal("expected one probe of the unrelated module")
	}
	// A watcher can change a still-unparsed source without changing its state.
	q.add(other, `module B; include("../views/use0.jl"); end`)
	refs(count - 1)
	q.apply(other, "module B; end")
	refs(count)
}
