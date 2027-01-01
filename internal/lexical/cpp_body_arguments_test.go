package lexical

import (
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func TestCPPBodyArgumentEvidence(t *testing.T) {
	const header = "namespace image { int measure(int value); }\n"
	const include = "#include \"api.hpp\"\n"
	const body = include + "int image::measure(int value) { return value; }\n"
	const field = "struct Pixel { int code; };\n"
	const functor = "struct Count { int operator()() const { return 2; } };\n"
	const err = "#include <cerrno>\n"
	const indirect = "#include \"indirect.hpp\"\n"
	for _, tc := range []struct {
		name, prefix, params, arg string
		exact                     bool
	}{
		{"plain field", field, "Pixel p", "p.code", true},
		{"unnamed namespace", field, "Pixel p", "p.code", true},
		{"pointer field", field, "const Pixel *p", "p->code", true},
		{"private field", "class Pixel { int code; };", "Pixel p", "p.code", false},
		{"volatile field", "struct Pixel { volatile int code; };", "Pixel p", "p.code", false},
		{"wrong field type", "struct Pixel { double code; };", "Pixel p", "p.code", false},
		{"macro field", field + "#define code other\n", "Pixel p", "p.code", false},
		{"wrong operator", field, "Pixel *p", "p.code", false},
		{"wrong object", field, "Other p", "p.code", false},
		{"missing field", field, "Pixel p", "p.unknown", false},
		{"conditional field", "struct Pixel {\n#if UNKNOWN\nint code;\n#endif\n};", "Pixel p", "p.code", false},
		{"callable", functor, "Count x", "x()", true},
		{"callable member", functor, "", "x()", true},
		{"other operator", "struct Count { int operator()() const; int operator+(int); };", "Count x", "x()", true},
		{"wrong result", "struct Count { double operator()() const; };", "Count x", "x()", false},
		{"macro call", functor + "#define x() 1.5\n", "Count x", "x()", false},
		{"wrong arity", functor, "Count x", "x(1)", false},
		{"deleted", "struct Count { int operator()() = delete; };", "Count x", "x()", false},
		{"hidden", "class Count { int operator()() const; };", "Count x", "x()", false},
		{"const object", "struct Count { int operator()(); };", "const Count x", "x()", false},
		{"overloaded", "struct Count { int operator()(); double operator ()() const; };", "Count x", "x()", false},
		{"unresolved operator", "struct Count {\n#if UNKNOWN\nint operator()();\n#endif\n};", "Count x", "x()", false},
		{"system lvalue", err, "", "errno", true},
		{"domain", err, "", "EDOM", true},
		{"range", err, "", "ERANGE", true},
		{"multibyte", "#include <errno.h>\n", "", "EILSEQ", true},
		{"indirect include", indirect, "", "errno", true},
		{"optional include", "#if UNKNOWN\n" + err + "#endif\n", "", "EDOM", false},
		{"optional indirect", "#if UNKNOWN\n" + indirect + "#endif\n", "", "errno", false},
		{"no include", "", "", "ERANGE", false},
		{"project header", "#include <errno.h>\n", "", "errno", false},
		{"platform dependent", err, "", "EOTHER", false},
		{"local macro", err + "#define ERANGE 1.5\n", "", "ERANGE", false},
		{"local undef", err + "#undef EDOM\n", "", "EDOM", false},
		{"conditional undef", err + "#if UNKNOWN\n#undef errno\n#endif\n", "", "errno", false},
		{"transitive undef", indirect, "", "errno", false},
		{"flag redefinition", err, "", "errno", false},
		{"local value", "", "double ERANGE", "ERANGE", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code := tc.prefix + "\nint run(" + tc.params + "){ return image::measure(" + tc.arg + "); }\n"
			files := map[string]string{"/work/api.hpp": header, "/work/api.cc": body, "/work/indirect.hpp": err}
			idx := New("/work")
			switch tc.name {
			case "callable member":
				code = functor + "class Row { Count x; public: int run(); };\nint Row::run() { return image::measure(x()); }"
			case "unnamed namespace":
				code = "namespace {\n" + code + "}\n"
			case "project header":
				files["/work/errno.h"] = "struct Other {};"
			case "transitive undef":
				files["/work/indirect.hpp"] += "#undef errno\n"
			case "flag redefinition":
				if err := idx.SetFallbackFlags([]string{"-Derrno=1.5"}); err != nil {
					t.Fatal(err)
				}
			}
			files["/work/use.cc"] = include + code
			read := func(path string) []byte { return []byte(files[path]) }
			for path := range files {
				if err := idx.Update(protocol.FileURI(path), read(path)); err != nil {
					t.Fatal(err)
				}
			}
			at := nativePosition(t, files["/work/use.cc"], "measure(")
			for _, method := range []string{"definition", "declaration", "implementation"} {
				out, ok := idx.CPPQuery(t.Context(), "file:///work/use.cc", at, "textDocument/"+method, false, read)
				dst := "/work/api.hpp"
				if tc.exact && method != "declaration" {
					dst = "/work/api.cc"
				}
				got := out.Locations
				if !tc.exact && method == "implementation" {
					if len(got) != 0 {
						t.Errorf("unexpected implementation %v", got)
					}
					continue
				}
				want := nativePosition(t, files[dst], "measure(")
				if !ok || len(got) != 1 || got[0].URI != protocol.FileURI(dst) || got[0].Range.Start != want {
					t.Errorf("%s got %v, want %s at %v", method, got, dst, want)
				}
			}
		})
	}
}
