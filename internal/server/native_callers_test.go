package server

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/lexical"
	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func TestNativeCallerSelection(t *testing.T) {
	for _, tc := range []struct {
		name, api, caller, source, use string
		inputs                         map[string]string
		flags                          []string
	}{
		{
			name: "template and competing headers",
			api:  "lib/api.h", source: "namespace cmd { template<class T> T @Twice(T v) { return v+v; } }",
			caller: "src/main.cc", use: "#include <wrap.h>\nint f(){ return cmd::@Twice<int>(5); }",
			inputs: map[string]string{
				"src/CMakeLists.txt": "target_include_directories(test PRIVATE ../lib)",
				"lib/wrap.h":         "#include \"api.h\"\n",
				"src/duplicate.h":    "namespace cmd { int Twice(int); }",
				"src/ambiguous.cc":   "#include <wrap.h>\n#include \"duplicate.h\"\nint f(){ return cmd::Twice(7); }",
			},
		},
		{
			name:  "C++ calling conditional C macros",
			flags: []string{"-DENABLED"},
			api:   "api.h", source: "#if ENABLED\n#define @VALUE 42\n#else\n#define VALUE 0\n#endif\n",
			caller: "main.cpp", use: "#include \"wrapper.h\"\nint n = @VALUE;",
			inputs: map[string]string{
				"wrapper.h": "#include \"api.h\"\n",
				"shadow.c":  "#define VALUE 0\nint n = VALUE;",
			},
		},
		{
			name: "namespace macro outside matching header",
			api:  "api.hpp", source: "#include \"macros.hpp\"\nBEGIN_LIB\nnamespace detail { template<class T> T @get() { return T(); } }\nEND_LIB\n",
			caller: "main.cpp", use: "#include \"wrapper.hpp\"\nint f(){ return pkg::detail::@get<int>(); }",
			inputs: map[string]string{
				"macros.hpp":  "#include \"hidden.hpp\"\n",
				"hidden.hpp":  "#define BEGIN_LIB namespace pkg { inline namespace v2 {\n#define END_LIB } }\n",
				"wrapper.hpp": "// A prose #include mention.\n#  include \"api.hpp\"\n",
			},
		},
		{
			name: "case insensitive CMake command",
			api:  "api.cmake", source: "function(@make_lib name)\nendfunction()",
			caller: "CMakeLists.txt", use: "include(wrapper)\n@MaKe_LiB(test)",
			inputs: map[string]string{"wrapper.cmake": "include(api)"},
		},
		{
			name: "case sensitive CMake variable",
			api:  "api.cmake", source: "set(@Level 3)",
			caller: "CMakeLists.txt", use: "include(api)\nmessage(\"${@Level}\")",
			inputs: map[string]string{"other.cmake": "include(api)\nmessage(\"${LEVEL}\")"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			data := make(map[string][]byte)
			q := &loadQuery{manifest: newManifest(onDemand), syntax: lexical.New(root), ctx: context.Background(), progress: func(string, int, int) {}}
			if err := q.syntax.SetFallbackFlags(tc.flags); err != nil {
				t.Fatal(err)
			}
			add := func(name, source string) (string, protocol.Position) {
				path := filepath.Join(root, name)
				prefix, _, _ := strings.Cut(source, "@")
				lines := strings.Split(prefix, "\n")
				q.discover(path)
				data[path] = []byte(strings.ReplaceAll(source, "@", ""))
				return path, protocol.Position{Line: uint32(len(lines) - 1), Character: uint32(len(lines[len(lines)-1]))}
			}
			api, at := add(tc.api, tc.source)
			caller, use := add(tc.caller, tc.use)
			for name, text := range tc.inputs {
				add(name, text)
			}
			for i := 0; i < 40; i++ {
				add(fmt.Sprintf("unused%d%s", i, filepath.Ext(tc.api)), "")
			}
			peeks := 0
			q.peek = func(path string) ([]byte, error) { peeks++; return data[path], nil }
			parse := func(path string, source []byte) {
				if err := q.syntax.Update(fileURI(path), source); err != nil {
					t.Fatal(err)
				}
				q.mark(path, protocol.Parsed)
			}
			q.read = func(path string) { parse(path, data[path]) }
			check := func(path string, pos protocol.Position, want int) {
				t.Helper()
				q.prepareSnapshot("textDocument/references", path, pos)
				got := q.syntax.References(q.ctx, fileURI(path), pos, false)
				if len(got) != want || want == 1 && (got[0].URI != fileURI(caller) || got[0].Range.Start != use) {
					t.Fatalf("references from %s = %+v, want %d", path, got, want)
				}
			}
			check(api, at, 1)
			scans := peeks
			check(caller, use, 1)
			if scans == 0 || peeks != scans || q.loaded > len(tc.inputs)+2 {
				t.Fatalf("loaded %d files, reads %d -> %d", q.loaded, scans, peeks)
			}
			// A live buffer can disagree with the pinned or on-disk bytes.
			parse(caller, nil)
			check(api, at, 0)
			parse(caller, data[caller])
			check(api, at, 1)
			if peeks != scans {
				t.Fatal("overlay re-read untouched files")
			}
			// A newly discovered translation unit invalidates negative hints.
			ext := filepath.Ext(tc.caller)
			if tc.caller == "CMakeLists.txt" {
				ext = ".cmake"
			}
			add(filepath.Join(filepath.Dir(tc.caller), "extra"+ext), tc.use)
			check(api, at, 2)
			q.prepareSnapshot("oneLsp/referencesWithCoverage", api, at)
			if q.loaded != len(q.files) {
				t.Fatalf("coverage skipped %d files", len(q.files)-q.loaded)
			}
			check(api, at, 2)
			if len(tc.flags) > 0 {
				// A header overlay can change the branch without touching any callers.
				parse(api, []byte(strings.Replace(string(data[api]), "#if ENABLED", "#if UNKNOWN", 1)))
				check(api, at, 0)
				check(caller, use, 0)
				parse(api, []byte(strings.Replace(string(data[api]), "#if ENABLED", "#if 0", 1)))
				check(api, at, 0)
				check(caller, use, 2)
			}
		})
	}
}

func TestNativeDefinitionRetainsOnlyRelevantBranches(t *testing.T) {
	root := t.TempDir()
	entry := filepath.Join(root, "main.c")
	files := map[string]string{
		entry:                              "#include \"mid.h\"\n#include \"unrelated.h\"\nint f(){ return read_value() + other_value(); }",
		filepath.Join(root, "mid.h"):       "#include \"cycle.h\"\n# include \"api.h\"\n",
		filepath.Join(root, "cycle.h"):     "#include \"mid.h\"\n",
		filepath.Join(root, "api.h"):       "int read_value(void);",
		filepath.Join(root, "unrelated.h"): "#include \"other.h\"\n",
		filepath.Join(root, "other.h"):     "int other_value(void);",
	}
	for i := 0; i < 35; i++ {
		files[filepath.Join(root, fmt.Sprintf("f%d.h", i))] = ""
	}
	q := &loadQuery{manifest: newManifest(onDemand), syntax: lexical.New(root), ctx: t.Context(), progress: func(string, int, int) {}}
	for p := range files {
		q.discover(p)
	}
	peeks := 0
	q.peek = func(p string) ([]byte, error) { peeks++; return []byte(files[p]), nil }
	q.read = func(p string) {
		if err := q.syntax.Update(fileURI(p), []byte(files[p])); err != nil {
			t.Fatal(err)
		}
		q.mark(p, protocol.Parsed)
	}
	check := func(name, dst string) {
		t.Helper()
		at := protocol.Position{Line: 2, Character: uint32(strings.Index(strings.Split(files[entry], "\n")[2], name))}
		q.prepareSnapshot("textDocument/definition", entry, at)
		if got := q.syntax.Definition(fileURI(entry), at); len(got) != 1 || got[0].URI != fileURI(filepath.Join(root, dst)) {
			t.Fatalf("%s: %+v", name, got)
		}
	}
	check("read_value", "api.h")
	scans := peeks
	check("read_value", "api.h")
	if !q.pending(filepath.Join(root, "unrelated.h")) || scans == 0 || peeks != scans {
		t.Fatalf("unrelated header loaded or same query rescanned: loaded=%d, peeks=%d -> %d", q.loaded, scans, peeks)
	}
	api := filepath.Join(root, "api.h")
	at := protocol.Position{Character: 4}
	q.prepareSnapshot("textDocument/references", api, at)
	files[entry] += "\n// edit"
	q.read(entry)
	q.prepareSnapshot("textDocument/references", api, at)
	if !q.pending(filepath.Join(root, "unrelated.h")) {
		t.Fatal("overlay edit expanded the entire include graph")
	}
	check("other_value", "other.h")

	// A live header can now point at a different pending file. Candidate
	// selection must follow its unsaved edge rather than re-read mid.h.
	newAPI := filepath.Join(root, "f1.h")
	files[newAPI] = files[filepath.Join(root, "api.h")]
	mid := filepath.Join(root, "mid.h")
	if err := q.syntax.Update(fileURI(mid), []byte("#include \"f1.h\"\n")); err != nil {
		t.Fatal(err)
	}
	q.mark(mid, protocol.Parsed)
	check("read_value", "f1.h")

	// The fallback must still visit transitive headers after graph overflow.
	files[filepath.Join(root, "f2.h")] = strings.Repeat("#include \"f3.h\"\n", 50000)
	q.lastSearch = nil
	if _, needed := q.nativeCandidates(entry, "other_value", nil); needed != nil {
		t.Fatal("oversized include graph was retained")
	}
	check("other_value", "other.h")
}
