package lexical

import (
	"strings"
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

func TestCPPBodyMemberAddress(t *testing.T) {
	const include = "#include \"channel.hpp\"\n"
	const caller = include + "namespace image {\nPipe::~Pipe() { publish(head, &tail); }\n}\n"
	const api = "namespace image {\nvoid publish(io::Range<char> start, const io::Range<char>* end);\n" +
		"class Pipe { io::Range<char> head; io::Range<char> tail; public: ~Pipe(); };\n}\n"
	const body = include + "namespace image { void publish(io::Range<char> a, const io::Range<char>* b) {} }"
	const shape = "namespace io { template<class T> class Range {}; }\n"
	for _, tc := range []struct {
		name, declaration, use, record string
		exact                          bool
	}{
		{"same member type", api, caller, shape, true},
		{"member already const", strings.Replace(api, "io::Range<char> tail", "const io::Range<char> tail", 1), caller, shape, true},
		{"other argument", strings.Replace(api, "char> tail", "int> tail", 1), caller, shape, false},
		{"other class", strings.Replace(api, "Range<char> head", "Other<char> head", 1), caller, shape, false},
		{"unknown address", api, strings.Replace(caller, "&tail", "&missing", 1), shape, false},
		{"member shadow", api, strings.Replace(caller, "publish(", "double tail; publish(", 1), shape, false},
		{"unknown record", api, caller, "", false},
		{"record operator", api, caller, strings.Replace(shape, "{}", "{ int* operator&(); }", 1), false},
		{"free operator", api, caller, shape + "namespace io { int* operator &(Range<char>&); }", false},
		{"bitwise operator", api, caller, shape + "namespace io { int operator &(Range<char>, Range<char>); }", true},
		{"missing address", api, strings.Replace(caller, "&tail", "tail", 1), shape, false},
		{"overload", strings.Replace(api, "class Pipe", "void publish(io::Range<char>, io::Range<char>*); class Pipe", 1), caller, shape, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			idx := New("/app")
			files := map[string]string{
				"/app/channel.hpp": "#include \"range.hpp\"\n" + tc.declaration,
				"/app/range.hpp":   tc.record, "/app/pipe.cc": tc.use, "/app/channel.cc": body,
			}
			read := func(path string) []byte { return []byte(files[path]) }
			for path := range files {
				if err := idx.Update(protocol.FileURI(path), read(path)); err != nil {
					t.Fatal(err)
				}
			}
			for _, method := range []string{"definition", "declaration", "implementation"} {
				at := nativePosition(t, tc.use, "publish(")
				out, handled := idx.CPPQuery(t.Context(), "file:///app/pipe.cc", at, "textDocument/"+method, false, read)
				if !handled {
					t.Errorf("unhandled %s", method)
					continue
				}
				if !tc.exact {
					for _, loc := range out.Locations {
						if loc.URI == "file:///app/channel.cc" {
							t.Errorf("%s chose incompatible body %+v", method, out)
						}
					}
					continue
				}
				dst := "/app/channel.cc"
				if method == "declaration" {
					dst = "/app/channel.hpp"
				}
				if len(out.Locations) != 1 || out.Locations[0].URI != protocol.FileURI(dst) || out.Locations[0].Range.Start != nativePosition(t, files[dst], "publish(") {
					t.Errorf("%s got %+v, want %s", method, out, dst)
				}
			}
		})
	}
}

func TestCPPBodyArgumentLazyProjection(t *testing.T) {
	const api = "#include \"api.hpp\"\n"
	const caller = api + "#include \"row.hpp\"\n#include <atomic>\n" +
		"int Row::run() {\n  int n = image::measure(x());\n" +
		"  PORT_INIT static std::atomic<bool> once(false);\n  return n;\n}\n"
	const marker = "#define PORT_INIT constinit\n"
	const row = "struct Count { int operator()() const { return 1; } };\n" +
		"class Row { Count x; public: int run(); };\n"
	for _, tc := range []struct {
		name, header, attr string
		exact              bool
	}{
		{"lazy attribute and member", row, marker, true},
		{"wrong result", strings.Replace(row, "int operator", "double operator", 1), marker, false},
		{"unproven attribute", row, "#define PORT_INIT else\n", false},
		{"duplicate body", row, marker, false},
		{"incomplete search", row, marker, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := map[string]string{
				"/app/use.cc":   caller,
				"/app/api.hpp":  "namespace image { int measure(int n); }\n",
				"/app/api.cc":   api + "int image::measure(int n) { return n; }\n",
				"/app/decoy.cc": "namespace image { int measure(int n) { return n; } }\n",
				"/app/row.hpp":  "#include \"attr.hpp\"\n" + tc.header,
				"/app/attr.hpp": tc.attr,
			}
			if tc.name == "duplicate body" {
				files["/app/decoy.cc"] = api + files["/app/decoy.cc"]
			}
			idx := New("/app")
			read := func(path string) []byte { return []byte(files[path]) }
			add := func(path string) {
				t.Helper()
				if idx.files[path] != nil {
					return
				}
				if err := idx.Update(protocol.FileURI(path), read(path)); err != nil {
					t.Fatal(err)
				}
			}
			add("/app/use.cc")
			add("/app/api.hpp")
			at := nativePosition(t, caller, "measure(")
			load := func(path, name string, kind CPPDependency) bool {
				switch kind {
				case CPPArgumentHeaders:
					add("/app/row.hpp")
					add("/app/attr.hpp")
					return tc.name != "incomplete search"
				case CPPFunctionBodies:
					add("/app/api.cc")
					add("/app/decoy.cc")
					return true
				}
				return false
			}
			for _, method := range []string{"definition", "declaration", "implementation"} {
				out, ok := idx.CPPQuery(t.Context(), "file:///app/use.cc", at, "textDocument/"+method, false, read, load)
				if !tc.exact && method == "implementation" {
					if len(out.Locations) != 0 {
						t.Errorf("unexpected implementation %v", out.Locations)
					}
					continue
				}
				dst := "/app/api.hpp"
				if tc.exact && method != "declaration" {
					dst = "/app/api.cc"
				}
				if !ok || len(out.Locations) != 1 || out.Locations[0].URI != protocol.FileURI(dst) ||
					out.Locations[0].Range.Start != nativePosition(t, files[dst], "measure(") {
					t.Errorf("%s got %v, want %s", method, out.Locations, dst)
				}
			}
		})
	}
}
