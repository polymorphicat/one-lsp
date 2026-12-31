package lexical

import (
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	ts "github.com/tree-sitter/go-tree-sitter"
)

func TestHeaderNamespaceEvidence(t *testing.T) {
	parser := ts.NewParser()
	defer parser.Close()
	if err := parser.SetLanguage(Grammar("api.h")); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name   string
		source string
		want   bool
	}{
		{"guarded C++ API", "#ifndef API_H\n#define API_H\nnamespace api { int get(); }\n#endif\n", true},
		{"namespace in conditional branch", "#if C_ONLY\nint get();\n#else\nnamespace api { int get(); }\n#endif\n", true},
		{"C macro prototype", "/* namespace api { */\nAPI_PUBLIC(int) read(void);", false},
		{"C identifiers", "int namespace; int template;", false},
		{"C macro replacement", "#define OPEN namespace api {\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tree := parser.Parse([]byte(tc.source), nil)
			defer tree.Close()
			if got := hasCPPNamespace(tree.RootNode()); got != tc.want {
				t.Fatalf("namespace evidence = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestNativeLocalAndIncludeKeys(t *testing.T) {
	const path = "/app/main.c"
	idx := New("/app")
	if err := idx.Update(protocol.FileURI(path), []byte("#include \"api.h\"\nint get(int arg){ return arg; }")); err != nil {
		t.Fatal(err)
	}
	if err := idx.Update(protocol.FileURI("/app/api.h"), []byte("int read(void);")); err != nil {
		t.Fatal(err)
	}
	if target, key := idx.NativeCallerKey(path, protocol.Position{Character: 11}); target != "" || key != "" {
		t.Fatalf("include aliases require exhaustive search: %q, %q", target, key)
	}
	if target, key := idx.NativeCallerKey(path, protocol.Position{Line: 1, Character: 12}); target != path || key != "" {
		t.Fatalf("parameter must be local: %q, %q", target, key)
	}
}

func TestLiteralHeaderHintsPreserveUnusualIncludes(t *testing.T) {
	for _, tc := range []struct{ src, expected string }{
		{"#\tinclude \"a/b.h\"\r\n", "b.h"},
		{"# include <foo/sys.hpp>\n", "sys.hpp"},
		{"// an #include example\n#include \"keep.h\"\n", "keep.h"},
		{"#include /* platform */ \"config.hpp\"\n", "config.hpp"},
	} {
		got := map[string]bool{}
		if ok := HeaderIncludes("/project/api.h", []byte(tc.src), func(child string) { got[child] = true }); ok && !got[tc.expected] {
			t.Errorf("missed %q from %q: %v", tc.expected, tc.src, got)
		}
	}
}
