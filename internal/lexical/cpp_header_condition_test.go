package lexical

import "testing"

func TestCPPDefinitionUnderFeatureFromHeader(t *testing.T) {
	const method = "struct Row{int run();};\n"
	const include = "#include \"api.hpp\"\n"
	const feature = "#define HAS_ROW 1\n"
	const call = "#ifdef HAS_ROW\nint f(Row r){return r.^run();}\n#endif\n"
	for _, tc := range []struct{ name, header, body string }{
		{"direct", feature + "struct Row{int @run();};\n", include + call},
		{"guard", "#ifndef API_H\n#define API_H\n" + feature + "struct Row{int @run();};\n#endif\n", "// banner\n" + include + "// banner\n" + call},
		{"conditional macro", "#ifdef PLATFORM\n" + feature + "#endif\n" + method, include + call},
		{"missing macro", method, include + call},
		{"comment", "// " + feature + method, include + call},
		{"wrong name", "#define OTHER 1\n" + method, include + call},
		{"hidden in header", feature + "#undef HAS_ROW\n" + method, include + call},
		{"hidden by caller", feature + method, include + "#undef HAS_ROW\n" + call},
		{"opaque include", feature + "#include <other.h>\n" + method, include + call},
		{"other declaration", "int HAS_ROW;\n" + method, include + call},
		{"disabled arm", feature + method, include + "#ifdef HAS_ROW\n#else\nint f(Row r){return r.^run();}\n#endif\n"},
	} {
		t.Run(tc.name, func(t *testing.T) { cppTarget(t, tc.header, tc.body) })
	}
}

func TestCPPPrototypeUnderFeatureFromHeader(t *testing.T) {
	const feature = "#define HAS_ROW 1\n"
	const header = "struct Row{int @run();};\n"
	const body = "#include \"api.hpp\"\n#ifdef HAS_ROW\nint Row::^run(){return 1;}\n#endif\n"
	cppTarget(t, feature+header, body)
	cppTarget(t, "struct Row{int run();};\n", body)
	cppTarget(t, feature+"#undef HAS_ROW\nstruct Row{int run();};\n", body)
	cppTarget(t, header, body, "-DHAS_ROW=1")
	cppTarget(t, "struct Row{int run();};\n", body, "-UHAS_ROW")
}

func TestCPPAccessAfterConditionalFields(t *testing.T) {
	const call = "#include \"api.hpp\"\nint f(Row r){return r.^run();}\n"
	const ordinary = "#ifdef PLATFORM\n// platform method\nint variant(int);\n#endif\n"
	const start = "struct Row {\n"
	const end = "int run();\n};\n"
	cppTarget(t, start+ordinary+"int @run();\n};\n", call)
	cppTarget(t, start+"private:\n"+ordinary+end, call)
	cppTarget(t, start+"#ifdef PLATFORM\nprivate:\n#endif\n"+end, call)
	cppTarget(t, start+"#ifdef PLATFORM\nint extra;\n#else\nprotected:\n#endif\n"+end, call)
	cppTarget(t, start+"#if TARGET\nint run(int);\n#endif\n"+end, call)
}

func TestCPPConstructorInitializerDefinition(t *testing.T) {
	const call = "#include \"api.hpp\"\nRow::Row(int id) : ^id(id) {}\n"
	const guarded = "#include \"api.hpp\"\n#ifdef HAS_ROW\nRow::Row(int id) : ^id(id) {}\n#endif\n"
	const declared = "class Row { public: Row(int); private: int @id; };\n"
	cppTarget(t, declared, call)
	cppTarget(t, "#define HAS_ROW 1\n"+declared, guarded)
	cppTarget(t, "class Row { public: Row(int); private: int id; };\n", guarded)
	cppTarget(t, "struct Row { Row(bool); int id; };", call)
	cppTarget(t, "struct Row { Row(int); static int id; };", call)
	cppTarget(t, "struct Base { int id; }; struct Row : public Base { Row(int); };", call)
	cppTarget(t, "struct Other { int id; }; struct Row { Row(int); };", call)
}
