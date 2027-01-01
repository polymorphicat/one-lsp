package server

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/lexical"
	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func TestColdCPPTypedRequests(t *testing.T) {
	for _, tc := range []struct{ method, src, word, dst, target string }{
		{"completion", "main.cpp", "cost()", "lib.hpp", "cost"},
		{"definition", "main.cpp", "cost()", "lib.hpp", "cost() const ="},
		{"definition", "main.cpp", "emit(value)", "lib.hpp", "emit(double"},
		{"definition", "wrapper.cpp", "push<int>(v,d)", "push.hpp", "push(T v"},
		{"implementation", "lib.hpp", "cost() const =", "derived.hpp", "cost() const override"},
		{"implementation", "palette.hpp", "shade(int", "color.cc", "shade(int"},
		{"references", "lib.hpp", "emit(int", "main.cpp", "WRAP(3)"},
	} {
		t.Run(tc.method+tc.word, func(t *testing.T) {
			root := t.TempDir()
			path := func(file string) string { return filepath.Join(root, file) }
			files := map[string]string{
				path("push.hpp"):    "template<class T>int push(T v,double n){return v;}template<class T>int push(double n,T v){return v;}",
				path("wrapper.cpp"): "#include \"push.hpp\"\nint push(int v,double d){return push<int>(v,d);} int push(double d,int v){return push<int>(d,v);}",
				path("lib.hpp"):     "struct Engine { virtual int cost() const = 0; };\nint emit(int i){return i;} int emit(double d){return 0;}\n#define WRAP(x) emit(x)\n",
				path("derived.hpp"): "#include \"lib.hpp\"\nstruct Motor : Engine { int cost() const override { return 2; } };",
				path("main.cpp"):    "#include \"lib.hpp\"\nint run(Engine &e){auto value=3.5; return e.cost()+emit(value)+WRAP(3);}",
				path("palette.hpp"): "namespace art { int shade(int code); }\n",
				path("color.cc"):    "#include \"palette.hpp\"\nint art::shade(int n){return n;}",
				path("render.cc"):   "#include \"palette.hpp\"\nint paint(){return art::shade(2);}",
			}
			// Free functions only need includers with the matching spelling.
			// A class hierarchy search would unnecessarily load every file.
			for i := range 36 {
				files[path(fmt.Sprintf("ignored%d.cpp", i))] = "#include \"palette.hpp\"\nint other();"
			}
			idx := lexical.New(root)
			w := workspace{syntax: idx, languages: []string{"cpp"}, manifest: newManifest(onDemand)}
			q := &loadQuery{manifest: w.manifest, syntax: idx, ctx: t.Context(), progress: func(string, int, int) {}}
			for name := range files {
				q.discover(name)
			}
			read := func(p string) []byte { return []byte(files[p]) }
			q.peek = func(p string) ([]byte, error) { return read(p), nil }
			q.read = func(p string) {
				if err := idx.Update(fileURI(p), read(p)); err != nil {
					t.Fatal(err)
				}
				q.mark(p, protocol.Parsed)
			}
			pos := func(file, word string) protocol.Position {
				start, _, ok := strings.Cut(files[path(file)], word)
				if !ok {
					t.Fatalf("missing %s", word)
				}
				return protocol.Position{Line: uint32(strings.Count(start, "\n")), Character: uint32(len(start) - strings.LastIndexByte(start, '\n') - 1)}
			}
			uri, at, method := fileURI(path(tc.src)), pos(tc.src, tc.word), "textDocument/"+tc.method
			w.prepare(q, method, uri, "", at)
			if tc.method == "completion" {
				at.Character += 2
				items, ok := idx.CPPComplete(t.Context(), uri, at, read, &w.manifest.lastCPP)
				if !ok || len(items) != 1 || items[0].Label != tc.target || q.loaded != 2 {
					t.Fatalf("on-demand completion %+v (loaded %d)", items, q.loaded)
				}
				return
			}
			if tc.method == "implementation" && q.loaded != 1 {
				t.Fatalf("loaded %d files before resolving the declaration", q.loaded)
			}
			r, ok := idx.CPPQuery(t.Context(), uri, at, method, false, read, q.cppSearch)
			if tc.method == "implementation" && q.loaded != 3 {
				t.Fatalf("expected only the declaration and two relevant includers, loaded %d", q.loaded)
			}
			if !ok || !r.Resolved || len(r.Locations) != 1 || r.Locations[0].URI != fileURI(path(tc.dst)) || r.Locations[0].Range.Start != pos(tc.dst, tc.target) {
				t.Fatalf("got %+v", r)
			}
			if tc.method == "definition" && q.loaded > 2 {
				t.Fatalf("loaded %d files for a single-header lookup", q.loaded)
			}
		})
	}
}
