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
	const instance = "namespace image { class Kernel { public:\nint filter(int) const;\nint filter(double) const;\n}; }"
	const methods = "int image::Kernel::filter(double n) const { return n; }\nint image::Kernel::filter(int n) const { return n; }\n"
	const onValue = "int run(const image::Kernel& k) { return k.^filter(1); }"
	const onPointer = "int run(image::Kernel* k) { return k->^filter(2.5); }"
	const inherited = "namespace image { class Base { protected:\nstatic int filter();\n}; struct Derived : Base { int run(); }; }"
	const idle = "int image::Base::filter() { return 1; }\n"
	const implicit = "int image::Derived::run() { return ^filter(); }"
	const member = "namespace image { class Kernel { public:\nstatic int filter(int);\nstatic int filter(double);\n}; }"
	const factory = "int image::Kernel::filter(int n) { return n; }\nint image::Kernel::filter(double n){ return n; }\n"
	const qualified = "int apply(int n) { return image::Kernel::^filter(n); }"
	for _, tc := range []struct {
		name, api, body, use string
		proto, impl          int
	}{
		{"instance reference", instance, include + methods, onValue, 1, 2},
		{"instance pointer", instance, include + methods, onPointer, 2, 1},
		{"wrong instance owner", instance, include + strings.ReplaceAll(methods, "Kernel", "Other"), onValue, 1, -1},
		{"wrong instance operator", instance, include + methods, strings.Replace(onPointer, "->", ".", 1), -1, -1},
		{"wrong instance receiver", instance, include + methods, strings.Replace(onValue, "Kernel", "Other", 1), -1, -1},
		{"instance cv mismatch", instance, include + strings.ReplaceAll(methods, " const ", " "), onValue, 1, -1},
		{"private instance", strings.Replace(instance, "public", "private", 1), include + methods, onValue, -1, -1},
		{"instance conversion", "struct Kernel { int filter(double); };", include + "int Kernel::filter(double x){ return x; }", "int run(Kernel& k){ return k.^filter(1); }", 0, -1},
		{"instance conditional", instance, include + "#ifdef MAYBE\n" + methods + "#endif\n", onValue, 1, -1},
		{"inherited static", inherited, include + idle, implicit, 1, 1},
		{"private inherited", strings.Replace(inherited, "protected", "private", 1), include + idle, implicit, -1, -1},
		{"nonmember protected", inherited, include + idle, "int run() { return image::Base::^filter(); }", -1, -1},
		{"wrong derived name", inherited, include + idle, strings.Replace(implicit, "Derived", "Wrong", 1), -1, -1},
		{"wrong base body", inherited, include + strings.ReplaceAll(idle, "Base", "Other"), implicit, 1, -1},
		{"qualified static", member, include + factory, qualified, 1, 1},
		{"relative static", member, include + factory, "namespace image { int apply() { return Kernel::^filter(1.5); }}", 2, 2},
		{"wrong static owner", member, include + strings.ReplaceAll(factory, "Kernel", "Other"), qualified, 1, -1},
		{"wrong static namespace", member, include + strings.ReplaceAll(factory, "image", "other"), qualified, 1, -1},
		{"wrong static qualifier", member, include + factory, strings.Replace(qualified, "Kernel", "Other", 1), -1, -1},
		{"nonstatic member", strings.ReplaceAll(member, "static ", ""), include + factory, qualified, -1, -1},
		{"private static", strings.Replace(member, "public", "private", 1), include + factory, qualified, -1, -1},
		{"unknown static overload", member, include + factory, strings.Replace(qualified, "filter(n)", "filter(missing)", 1), -1, -1},
		{"missing static overload", member, include + factory, strings.Replace(qualified, "filter(n)", "filter()", 1), -1, -1},
		{"static wrong result", member, include + strings.ReplaceAll(factory, "int image", "double image"), qualified, 1, -1},
		{"static wrong signature", member, include + strings.ReplaceAll(factory, "int n", "long n"), qualified, 1, -1},
		{"static no include", member, factory, qualified, 1, -1},
		{"static competing declaration", member, include + "#include \"shadow.hpp\"\n" + factory, qualified, 1, -1},
		{"static optional include", member, "#if MAYBE\n" + include + "#endif\n" + factory, qualified, 1, -1},
		{"static duplicate body", member, include + factory + factory, qualified, 1, -1},
		{"static conditional body", member, include + "#if MAYBE\n" + factory + "#endif\n", qualified, 1, -1},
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
		{"competing optional body", header, include + funcs + "#ifdef UNKNOWN\n" + funcs + "#endif\n", simple, 1, -1},
		{"other optional overload", header, include + funcs + "#ifdef UNKNOWN\nint image::filter(double n){ return 0; }\n#endif\n", simple, 1, 1},
		{"unrelated parse error", "namespace image {int filter(int);}", include + funcs, "int previous = ;\n" + simple, 0, 1},
		{"damage in caller", "namespace image {int filter(int);}", include + funcs, "int apply(int n){int y = ; return image::^filter(n);}", 0, -1},
		{"partial unknown argument", "namespace image {int filter(int);}", include + funcs, "int previous = ;\nint apply(){return image::^filter(missing);}", 0, -1},
		{"partial invalid pointer", "namespace image {int filter(int);}", include + funcs, "int previous = ;\nint apply(){return image::^filter(\"oops\");}", -1, -1},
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
				caller: before + after, api: tc.api, impl: tc.body, root + "shadow.hpp": member,
				root + "unrelated.cpp":     funcs + funcs,
				"file:///other/filter.hpp": tc.api, "file:///other/filter.cpp": include + funcs,
			}
			idx := New("/work", "/other")
			for uri, body := range files {
				if err := idx.Update(uri, []byte(body)); err != nil {
					t.Fatal(err)
				}
			}
			read := func(path string) []byte { return []byte(files[protocol.FileURI(path)]) }
			for _, method := range []string{"declaration", "definition", "implementation"} {
				uri, line := api, tc.proto
				if method == "implementation" || method == "definition" && tc.impl >= 0 {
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

func TestCPPFreeFunctionPrototypeSelection(t *testing.T) {
	const header = "namespace color {\nint channel(int code);\nint channel(double value);\n}\n"
	const include = "#include \"color.h\"\n"
	const impl = include + "int color::channel(double v){return 0;}\nint color::channel(int i){return i;}\n"
	const rival = include + "#if OPTIONAL\nint color::channel(int i){return 0;}\n#endif\n"
	for _, tc := range []struct {
		name, option string
		unique       bool
	}{
		{"disabled", "-DOPTIONAL=0", true},
		{"unknown", "", false},
		{"enabled", "-DOPTIONAL=1", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			idx := New("/app", "/elsewhere")
			if tc.option != "" {
				if err := idx.SetFallbackFlags([]string{tc.option}); err != nil {
					t.Fatal(err)
				}
			}
			files := map[string]string{
				"/app/color.h": header, "/app/channels.cc": impl, "/app/optional.cpp": rival,
				"/app/other.cpp":     include + "namespace other { int channel(double n) {return 3;} }",
				"/elsewhere/color.h": header, "/elsewhere/channels.cc": impl,
			}
			read := func(path string) []byte { return []byte(files[path]) }
			for path := range files {
				if err := idx.Update(protocol.FileURI(path), read(path)); err != nil {
					t.Fatal(err)
				}
			}
			for _, typ := range []string{"int", "double"} {
				at := nativePosition(t, header, "channel("+typ)
				got, handled := idx.CPPQuery(t.Context(), "file:///app/color.h", at, "textDocument/implementation", false, read)
				if !handled {
					t.Fatalf("%s unhandled", typ)
				}
				if typ == "int" && !tc.unique {
					if got.Resolved || len(got.Locations) != 0 {
						t.Errorf("ambiguous body %v", got)
					}
					continue
				}
				want := nativePosition(t, impl, "channel("+typ)
				if !got.Resolved || len(got.Locations) != 1 || got.Locations[0].URI != "file:///app/channels.cc" || got.Locations[0].Range.Start != want {
					t.Errorf("implementation for %s = %v, want %v", typ, got, want)
				}
			}
		})
	}
}
