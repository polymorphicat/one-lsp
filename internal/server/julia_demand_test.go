package server

import (
	"fmt"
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
					t.Fatal("inspected unrelated directories")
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
