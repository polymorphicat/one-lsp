package lexical

import (
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func TestCPPFeatureWriters(t *testing.T) {
	const include = "#include \"api.hpp\"\n"
	const config = "#include \"config.hpp\"\n"
	const feature = "#define HAS(x) QUERY(x)\n"
	const versions = "#if HAS(fast)\n#define PICK(x) use(x)\n#else\n#define PICK(x) slow(x)\n#endif\n"
	const call = "int use() { return ^PICK(0); }\n"
	const enabled = "-DPROFILE_fast=1"
	const disabled = "-DPROFILE_fast=0"
	for _, tc := range []struct {
		name, cfg, header, caller, flag string
		line                            int
	}{
		{"on", feature, config + versions, include + call, enabled, 2},
		{"banner and recovery", feature, "// banner\n// more text\n" + config + versions + "void unfinished(", include + call, enabled, 4},
		{"off", feature, config + versions, include + call, disabled, 4},
		{"missing", feature, config + versions, include + call, "-DPROFILE_faster=1", -1},
		{"unknown config", "#ifdef FUTURE\n" + feature + "#endif\n", config + versions, include + call, enabled, -1},
		{"unknown argument", feature + "#if FUTURE\n#define fast other\n#endif\n", config + versions, include + call, enabled, -1},
		{"defined argument", feature + "#define fast other\n", config + versions, include + call, enabled, -1},
		{"comment", "// " + feature, config + versions, include + call, enabled, -1},
		{"string", "const char* v=R\"(\n" + feature + ")\";\n", config + versions, include + call, enabled, -1},
		{"late include", feature, versions + config, include + call, enabled, -1},
		{"optional include", feature, "#if TARGET\n" + config + "#endif\n" + versions, include + call, enabled, -1},
		{"undef", feature + "#undef HAS\n", config + versions, include + call, enabled, -1},
		{"hidden in caller", feature, config + versions, include + "#undef PICK\n" + call, enabled, -1},
		{"inactive", feature, config + versions, include + "#if 0\n" + call + "#endif\n", enabled, -1},
		{"unknown", feature, config + versions, include + "#if MAYBE\n" + call + "#endif\n", enabled, -1},
		{"function macro requires parentheses", feature, config + versions, include + "int v=^PICK;\n", enabled, -1},
		{"commented invocation", feature, config + versions, include + "// ^PICK(1)\n", enabled, -1},
		{"quoted invocation", feature, config + versions, include + "const char* v=\"^PICK(1)\";\n", enabled, -1},
		{"late invocation", feature, config + versions, call + include, enabled, -1},
		{"ambiguous writers", feature, config + "#include \"shadow.hpp\"\n" + versions, include + call, enabled, -1},
		{"ambiguous redefinition", feature, config + versions, include + "#include \"shadow.hpp\"\n" + call, enabled, -1},
		{"earlier sibling", feature, config + versions, "#include \"toggle.hpp\"\n" + include + call, enabled, 4},
		{"earlier nested sibling", feature, config + versions, "#include \"group.hpp\"\n" + call, enabled, 4},
		{"optional sibling", feature, config + versions, "#if UNKNOWN\n#include \"toggle.hpp\"\n#endif\n" + include + call, enabled, -1},
		{"later sibling", feature, config + versions, include + "#include \"toggle.hpp\"\n" + call, enabled, 2},
		{"late change", feature, config + versions, include + "#undef PROFILE_fast\n" + call, enabled, 2},
		{"intervening change", feature, config + versions, "#include \"toggle.hpp\"\n#undef PROFILE_fast\n" + include + call, enabled, -1},
		{"header re-enables flag", "#define DEFAULT 1\n", config + "#if DEFAULT\n#define PICK(x) use(x)\n#else\n#define PICK(x) slow(x)\n#endif\n", include + call, "-UDEFAULT", 2},
		{"caller sees flag", "#define DEFAULT 1\n", config + "#define PICK(x) use(x)\n", include + "#ifdef DEFAULT\n" + call + "#endif\n", "-UDEFAULT", 1},
		{"caller sees disabled flag", "#undef DEFAULT\n", config + "#define PICK(x) use(x)\n", include + "#ifdef DEFAULT\n" + call + "#endif\n", "-DDEFAULT", -1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const root = "file:///src/"
			const main = root + "run.cpp"
			at := renamePosition(strings.Split(tc.caller, "^")[0])
			files := map[string]string{
				main:                   strings.Replace(tc.caller, "^", "", 1),
				root + "api.hpp":       tc.header,
				root + "config.hpp":    tc.cfg,
				root + "shadow.hpp":    "#define HAS(x) 0\n#undef PICK\n",
				root + "toggle.hpp":    "#undef PROFILE_fast\n#define PROFILE_fast 0\n",
				root + "group.hpp":     "#include \"toggle.hpp\"\n" + include,
				root + "unrelated.hpp": "#define PICK(x) 0\n" + feature,
			}
			idx := New("/src")
			if err := idx.SetFallbackFlags([]string{"-DQUERY(x)=PROFILE_##x", tc.flag}); err != nil {
				t.Fatal(err)
			}
			for uri, body := range files {
				if err := idx.Update(uri, []byte(body)); err != nil {
					t.Fatal(err)
				}
			}
			read := func(path string) []byte { return []byte(files[protocol.FileURI(path)]) }
			out, handled := idx.CPPQuery(t.Context(), main, at, "textDocument/definition", false, read)
			got := out.Locations
			if !handled {
				got = idx.Definition(main, at)
			}
			if tc.line < 0 {
				if len(got) > 0 {
					t.Errorf("unexpected match %v", got)
				}
			} else if len(got) != 1 || got[0].URI != root+"api.hpp" || int(got[0].Range.Start.Line) != tc.line || got[0].Range.Start.Character != 8 {
				t.Errorf("got %v, want api.hpp line %d", got, tc.line)
			}
		})
	}
}

func TestCPPRecoveredMacroDeclarators(t *testing.T) {
	const call = "#include \"api.hpp\"\n"
	const suffix = "struct Guard { void release() ^REQUIRES(mu) { cancel(); } };\n"
	const function = "extern \"C\" WEAK void ^EXPORT(api)(int);\n"
	cppCheckTarget(t, "#define @REQUIRES(x) __attribute__((requires_capability(x)))\n", call+suffix, true)
	cppCheckTarget(t, "#define @EXPORT(x) x##suffix\n", call+function, true)
	cppCheckTarget(t, "#ifdef SYS\n#define EXPORT(x) x##suffix\n#endif\n", call+function, true)
	cppCheckTarget(t, "#define REQUIRES(x) x\n", call+"#undef REQUIRES\n"+suffix, true)
	cppCheckTarget(t, "void REQUIRES(int);\n", call+suffix, true)
}

func TestCPPStaticCallInInitializer(t *testing.T) {
	const result = "struct Result { int value; Result(); };"
	const init = "#include \"api.hpp\"\nResult::Result() : value(Source::^read()) {}\n"
	for _, tc := range []struct{ name, header string }{
		{"static", "struct Source { static int @read(); };"},
		{"namespace decoy", "namespace other { struct Source { static int read(); }; }"},
		{"nonstatic", "struct Source { int read(); };"},
		{"wrong arity", "struct Source { static int read(int); };"},
		{"private", "class Source { static int read(); };"},
		{"conditional", "#if TARGET\nstruct Source { static int read(); };\n#endif\n"},
	} {
		t.Run(tc.name, func(t *testing.T) { cppTarget(t, tc.header+result, init) })
	}
}

func TestCPPConditionalAliases(t *testing.T) {
	const use = "#include \"api.hpp\"\nnet::^Word id;"
	const header = "namespace net {\n#if LEVEL >= 2\nusing Word = long;\n#else\nusing Word = int;\n#endif\n}\n"
	cppTarget(t, strings.Replace(header, "Word = long", "@Word = long", 1), use, "-DLEVEL=2")
	cppTarget(t, strings.Replace(header, "Word = int", "@Word = int", 1), use, "-DLEVEL=1")
	cppTarget(t, header, use)
	cppTarget(t, header, strings.Replace(use, "net::", "other::", 1), "-DLEVEL=2")
}

func TestCPPHeaderOverridesInitialTypeChoice(t *testing.T) {
	const root = "file:///src/"
	const use = "#include \"api.hpp\"\nWord word;\nmodel::Word other;\n"
	const header = "#include \"dialect.hpp\"\n#if NEW\nusing Word=long;\nnamespace model {using Word=long;}\n#else\nusing Word=int;\nnamespace model {using Word=int;}\n#endif\n"
	for _, tc := range []struct {
		config string
		line   int
	}{
		{"#define NEW 1\n", 2},
		{"#undef NEW\n", 5},
		{"#if LATER\n#define NEW 1\n#endif\n", -1},
	} {
		idx := New("/src")
		if err := idx.SetFallbackFlags([]string{"-UNEW"}); err != nil {
			t.Fatal(err)
		}
		files := map[string]string{"api.hpp": header, "dialect.hpp": tc.config, "use.cpp": use}
		for path, body := range files {
			if err := idx.Update(root+path, []byte(body)); err != nil {
				t.Fatal(err)
			}
		}
		read := func(path string) []byte { return []byte(files[strings.TrimPrefix(path, "/src/")]) }
		for i, at := range []protocol.Position{{Line: 1}, {Line: 2, Character: 7}} {
			out, handled := idx.CPPQuery(t.Context(), root+"use.cpp", at, "textDocument/definition", false, read)
			got := out.Locations
			if !handled {
				got = idx.Definition(root+"use.cpp", at)
			}
			if tc.line < 0 {
				if len(got) > 0 {
					t.Errorf("unexpected target %v", got)
				}
			} else if len(got) != 1 || got[0].URI != root+"api.hpp" || int(got[0].Range.Start.Line) != tc.line+i {
				t.Errorf("config %q at %v yielded %v, want line %d", tc.config, at, got, tc.line+i)
			}
		}
	}
}
