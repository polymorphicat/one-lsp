package lexical

import (
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func TestCPPDefinitionAndDeclarationAtCall(t *testing.T) {
	const header = "namespace image {\nint filter(int component);\nint filter(const char *label);\n}\n"
	const include = "#include \"filter.hpp\"\n"
	const funcs = "int image::filter(int v){ return v; }\nint image::filter(const char*) { return 0; }\n"
	const simple = "int apply(int n, const char* text){ return image::^filter(n); }\n"
	const ptrHeader = "namespace image {\nint filter(char* name);\nint filter(const char* name);\n}\n"
	const ptrFuncs = "int image::filter(char *p){return 1;}\nint image::filter(const char*){return 2;}\n"
	for _, tc := range []struct {
		name, api, body, use string
		proto, impl          int
	}{
		{"integer", header, include + funcs, simple, 1, 1},
		{"pointer", header, include + funcs, strings.Replace(simple, "filter(n)", "filter(text)", 1), 2, 2},
		{"literal", header, include + funcs, strings.Replace(simple, "filter(n)", "filter(\"value\")", 1), 2, 2},
		{"mutable pointee", ptrHeader, include + ptrFuncs, "int apply(char *p) { return image::^filter(p); }", 1, 1},
		{"constant pointee", ptrHeader, include + ptrFuncs, "int apply(const char *p) { return image::^filter(p); }", 2, 2},
		{"wrong pointee qualification", ptrHeader, include + "int image::filter(char *p){return 1;}\n", "int apply(const char *p) { return image::^filter(p); }", 2, -1},
		{"drops pointee const", "namespace image { int filter(char*); }", include + ptrFuncs, "int apply(const char *p) { return image::^filter(p); }", -1, -1},
		{"adds pointee const", "namespace image { int filter(const char*); }", include + ptrFuncs, "int apply(char *p) { return image::^filter(p); }", 0, -1},
		{"different scalar pointee", "namespace image { int filter(const char*); }", include + ptrFuncs, "int apply(double *p) { return image::^filter(p); }", -1, -1},
		{"wrong caller namespace", header, include + funcs, strings.Replace(simple, "image::", "other::", 1), -1, -1},
		{"namespace block", header, include + "namespace image { int filter(int n) { return n; } }", simple, 1, 1},
		{"one prototype", "namespace image {\nint filter(int);\n}", include + funcs, simple, 1, 1},
		{"remaining pointer", "namespace image {int filter(const char*);}", include + funcs, simple, -1, -1},
		{"remaining scalar", "namespace image {int filter(int);}", include + funcs, strings.Replace(simple, "filter(n)", "filter(text)", 1), -1, -1},
		{"null pointer conversion", "namespace image {\nint filter(const char*);\n}", include + funcs, strings.Replace(simple, "filter(n)", "filter(0)", 1), 1, -1},
		{"numeric conversion", "namespace image {\nint filter(double);\n}", include + strings.Replace(funcs, "int v", "double v", 1), simple, 1, -1},
		{"lambda conversion", "namespace image {\nint filter(Callback fn);\n}", include + "int image::filter(Callback fn) { return 5; }", "int apply(){auto f = []() {}; return image::^filter(f); }", 1, -1},
		{"ambiguous lambda conversion", "namespace image {int filter(Callback fn); int filter(Consumer fn);}", include + "int image::filter(Callback fn) { return 5; }", "int apply(){auto f = []() {}; return image::^filter(f); }", -1, -1},
		{"wrong namespace", header, include + strings.ReplaceAll(funcs, "image::", "other::"), simple, 1, -1},
		{"wrong parameter", header, include + strings.Replace(funcs, "int v", "float v", 1), simple, 1, -1},
		{"wrong return", header, include + strings.Replace(funcs, "int image", "bool image", 1), simple, 1, -1},
		{"no include", header, funcs, simple, 1, -1},
		{"late include", header, funcs + include, simple, 1, -1},
		{"optional include", header, "#ifdef UNKNOWN\n" + include + "#endif\n" + funcs, simple, 1, -1},
		{"conditional body", header, include + "#ifdef UNKNOWN\n" + funcs + "#endif\n", simple, 1, -1},
		{"duplicate body", header, include + funcs + funcs, simple, 1, -1},
		{"missing argument", header, include + funcs, strings.Replace(simple, "filter(n)", "filter()", 1), -1, -1},
		{"unknown argument", header, include + funcs, strings.Replace(simple, "filter(n)", "filter(missing)", 1), -1, -1},
		{"different pointer", header, include + funcs, strings.Replace(simple, "int n", "double *n", 1), -1, -1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const root = "file:///work/"
			const caller = root + "app.cpp"
			const api = root + "filter.hpp"
			const impl = root + "filter.cc"
			before, after, _ := strings.Cut(include+tc.use, "^")
			at := renamePosition(before)
			files := map[string]string{
				caller: before + after, api: tc.api, impl: tc.body,
				root + "unrelated.cpp":     funcs,
				"file:///other/filter.hpp": tc.api, "file:///other/filter.cpp": include + funcs,
			}
			idx := New("/work", "/other")
			for uri, body := range files {
				if err := idx.Update(uri, []byte(body)); err != nil {
					t.Fatal(err)
				}
			}
			read := func(path string) []byte { return []byte(files[protocol.FileURI(path)]) }
			for _, method := range []string{"declaration", "definition"} {
				uri, line := api, tc.proto
				if method == "definition" && tc.impl >= 0 {
					uri, line = impl, tc.impl
				}
				out, ok := idx.CPPQuery(t.Context(), caller, at, "textDocument/"+method, false, read)
				got := out.Locations
				if line < 0 {
					if len(got) != 0 {
						t.Errorf("%s unexpected %v", method, got)
					}
					continue
				}
				col := strings.Index(strings.Split(files[uri], "\n")[line], "filter")
				if !ok || len(got) != 1 || got[0].URI != uri || int(got[0].Range.Start.Line) != line || int(got[0].Range.Start.Character) != col {
					t.Errorf("%s got %v, want %s at %d,%d", method, got, uri, line, col)
				}
			}
		})
	}
}
