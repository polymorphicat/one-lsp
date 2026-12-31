package lexical

import "testing"

func TestCPPProjectedRecords(t *testing.T) {
	const api = "class HANDLED View { public: int read() const; };\n"
	const usage = "#include \"api.hpp\"\nint use(View v){return v.^read();}\n"
	const on = "#define HANDLED [[vendor::attribute]]\n"
	const off = "#define HANDLED\n"
	for _, tc := range []struct{ name, header string }{
		{"single", on + "class HANDLED View { public: int @read() const; };"},
		{"all annotations", "#if FEATURE\n" + on + "#else\n" + off + "#endif\nclass HANDLED View { public: int @read() const; };"},
		{"no definition", api},
		{"late definition", api + on},
		{"unknown single branch", "#if FEATURE\n" + on + "#endif\n" + api},
		{"structural substitution", "#if FEATURE\n" + on + "#else\n#define HANDLED Other {}; class\n#endif\n" + api},
		{"undefined", on + "#undef HANDLED\n" + api},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cppTarget(t, tc.header, usage)
			cppCheckFiles(t, tc.header+"\nvoid unfinished(", usage, true, false)
		})
	}
}
