package lexical

import (
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func checkCPPArgumentBody(t *testing.T, files map[string]string, call, name string, exact bool) {
	t.Helper()
	idx := New("/app")
	read := func(path string) []byte { return []byte(files[path]) }
	for path := range files {
		if err := idx.Update(protocol.FileURI(path), read(path)); err != nil {
			t.Fatal(err)
		}
	}
	at := nativePosition(t, files["/app/use.cc"], call)
	for _, method := range []string{"definition", "implementation", "declaration"} {
		result, ok := idx.CPPQuery(t.Context(), "file:///app/use.cc", at, "textDocument/"+method, false, read)
		got := result.Locations
		if !ok {
			t.Errorf("unhandled %s", method)
			continue
		}
		dst := "/app/api.cc"
		if !exact {
			if method == "implementation" {
				if len(got) != 0 {
					t.Errorf("unexpected %s %+v", method, got)
				}
				continue
			}
			dst = "/app/api.hpp"
		}
		if method == "declaration" {
			dst = "/app/api.hpp"
		}
		if len(got) != 1 || got[0].URI != protocol.FileURI(dst) || got[0].Range.Start != nativePosition(t, files[dst], name) {
			t.Errorf("%s got %+v, want %s", method, got, dst)
		}
	}
}

func TestCPPInstantiatedBody(t *testing.T) {
	const types = "namespace image { struct Mode {}; template<class T> using Tag = T; }\nnamespace alt { struct Mode {}; }\n"
	const inc = "#include \"api.hpp\"\n"
	const h = "#include \"shape.hpp\"\nnamespace image { namespace io {\nstruct Code {};\n" +
		"template<int bits> Code pack(const char* data, image::Mode flag);\n" +
		"extern template Code pack<4>(const char* data, image::Mode flag);\n" +
		"extern template Code pack<8>(const char* data, image::Mode flag);\n} }\n"
	const b = inc + "namespace image { namespace io {\n" +
		"template<int n> io::Code pack(const char* p, Mode flag) { return {}; }\n" +
		"template Code pack<4>(const char* p, Mode flag);\n" +
		"template Code pack<8>(const char* p, Mode flag);\n} }\n"
	const use = inc + "namespace image { io::Code write(image::Tag<const char*> data, Mode mode) { return io::pack<8>(data, mode); } }\n"
	for _, tc := range []struct {
		name, header, body, caller string
		exact                      bool
	}{
		{"two matching instantiations", h, b, use, true},
		{"other matching value", h, b, strings.Replace(use, "<8>", "<4>", 1), true},
		{"primary pointer", h, b, strings.Replace(use, "image::Tag<const char*>", "const char*", 1), true},
		{"no matching declaration", strings.Replace(h, "<8>", "<7>", 1), b, use, false},
		{"no matching definition", h, strings.Replace(b, "<8>", "<6>", 1), use, false},
		{"wrong result", h, strings.Replace(b, "io::Code pack", "int pack", 1), use, false},
		{"wrong type", h, strings.ReplaceAll(b, " Mode flag", " alt::Mode flag"), use, false},
		{"wrong argument", h, b, strings.Replace(use, "Mode mode", "alt::Mode mode", 1), false},
		{"missing const", h, b, strings.Replace(use, "const char*", "char*", 1), false},
		{"alias transforms type", h, b, use, false},
		{"uninstantiated value", h, b, strings.Replace(use, "<8>", "<7>", 1), false},
		{"unknown value", h, b, strings.Replace(use, "<8>", "<unknown>", 1), false},
		{"wrong instantiation", h, strings.Replace(b, "pack<8>(const char*", "pack<8>(double*", 1), use, false},
		{"wrong template", h, strings.Replace(b, "int n", "unsigned n", 1), use, false},
		{"wrong namespace", h, strings.Replace(b, "namespace io", "namespace other", 1), use, false},
		{"uncertain body", h, "#if UNKNOWN\n" + b + "#endif\n", use, false},
		{"extern definition", h, strings.Replace(b, "template Code pack<8>", "extern template Code pack<8>", 1), use, false},
		{"explicit specialization", h, strings.Replace(b, "} }\n", "template<> Code pack<8>(const char*, Mode) {return {};}\n} }\n", 1), use, false},
		{"value as type", h, b, use, false},
		{"duplicate instance", h, strings.Replace(b, "pack<4>", "pack<8>", 1), use, false},
		{"duplicate body", h, b, use, false},
		{"missing include", h, strings.TrimPrefix(b, inc), use, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := map[string]string{"/app/api.hpp": tc.header, "/app/shape.hpp": types, "/app/api.cc": tc.body, "/app/use.cc": tc.caller}
			if tc.name == "value as type" {
				files["/app/shape.hpp"] = strings.Replace(types, "struct Mode {}", "int Mode", 1)
			}
			if tc.name == "duplicate body" {
				files["/app/other.cc"] = b
			}
			if tc.name == "alias transforms type" {
				files["/app/shape.hpp"] = strings.Replace(types, "Tag = T", "Tag = T*", 1)
			}
			checkCPPArgumentBody(t, files, "pack<", "pack(", tc.exact)
		})
	}
}

func TestCPPPrimaryInstantiation(t *testing.T) {
	const h = "namespace pixel {\ntemplate<int N> int blend(int x);\n" +
		"extern template int blend<4>(int x);\n" +
		"extern template int blend<8>(int x);\n}\n"
	const b = "#include \"api.hpp\"\nnamespace pixel {\ntemplate<int K> int blend(int value) {return value*K;}\n" +
		"template int blend<8>(int value);\n" +
		"template int blend<4>(int value);\n}\n"
	for _, tc := range []struct {
		name, header, body string
		exact              bool
	}{
		{"same instantiations reordered", h, b, true},
		{"different instantiation", h, strings.Replace(b, "<4>", "<2>", 1), false},
		{"only one instantiated", h, strings.Replace(b, "template int blend<4>(int value);", "", 1), false},
		{"duplicate instantiation", h, strings.Replace(b, "<4>", "<8>", 1), false},
		{"missing extern", strings.Replace(h, "extern template int blend<8>(int x);", "", 1), b, false},
		{"wrong declaration", h, strings.Replace(b, "blend<8>(int value)", "blend<8>(double value)", 1), false},
		{"same name in another namespace", h, strings.Replace(b, "namespace pixel", "namespace other", 1), false},
		{"extra optional instance", h, strings.Replace(b, "\n}\n", "\n#if MAYBE\ntemplate int blend<2>(int);\n#endif\n}\n", 1), false},
		{"nonadjacent specialization", h, strings.Replace(b, "\n}\n", "\nint unrelated;\ntemplate<> int blend<8>(int v) {return v;}\n}\n", 1), false},
		{"unknown condition", h, strings.Replace(b, "template int blend<4>(int value);", "#if CHOOSE\ntemplate int blend<4>(int value);\n#endif", 1), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			idx := New("/app")
			files := map[string]string{"/app/api.hpp": tc.header, "/app/api.cc": tc.body}
			read := func(path string) []byte { return []byte(files[path]) }
			for p := range files {
				if err := idx.Update(protocol.FileURI(p), read(p)); err != nil {
					t.Fatal(err)
				}
			}
			for method, src := range map[string]string{"implementation": "/app/api.hpp", "declaration": "/app/api.cc"} {
				dst := "/app/api.hpp"
				if src == dst {
					dst = "/app/api.cc"
				}
				at := nativePosition(t, files[src], "blend(")
				result, ok := idx.CPPQuery(t.Context(), protocol.FileURI(src), at, "textDocument/"+method, false, read)
				got := result.Locations
				if !ok || !tc.exact && len(got) != 0 || tc.exact && (len(got) != 1 || got[0].URI != protocol.FileURI(dst) || got[0].Range.Start != nativePosition(t, files[dst], "blend(")) {
					t.Errorf("%s got %+v handled=%v, expect match=%v", method, got, ok, tc.exact)
				}
			}
		})
	}
}
