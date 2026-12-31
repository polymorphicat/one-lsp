package lexical

import (
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/indexcache"
	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func TestNativeFallbackFlags(t *testing.T) {
	const version = "#if defined(__cplusplus) && (__cplusplus >= 201703L)\nint pick(int);\n#else\nint pick(double);\n#endif\n"
	const cVersion = "#if !defined(__cplusplus) && 201112L <= __STDC_VERSION__\nint pick(int);\n#else\nint pick(double);\n#endif\n"
	const level = "#if VALUE > 3 && VALUE < 7 && VALUE != 5 && VALUE == (0x04u)\nint pick(int);\n#else\nint pick(double);\n#endif\n"
	const branches = "#ifdef FEATURE\nint pick(int);\n#else\nint pick(double);\n#endif\n"
	const macro = "#ifdef FEATURE\n#define pick(x) (x)\n#else\n#define pick(x) (x + 1)\n#endif\n"
	const braces = "#ifndef API_H\n#define API_H\n#ifdef __cplusplus\nextern \"C\" {\n#endif\nint pick(int);\n#ifdef __cplusplus\n}\n#endif\n#endif\n"
	for _, tc := range []struct {
		name, lang, header string
		flags              []string
		line               int
	}{
		{"cpp17", "cpp", version, []string{"-std=c++17"}, 1},
		{"cpp14", "cpp", version, []string{"-std=gnu++14"}, 3},
		{"cpp mode overridden", "cpp", version, []string{"-std=c++14", "--std=gnu++20"}, 1},
		{"cpp explicit define", "cpp", version, []string{"-D__cplusplus=199711L", "-std=c++17"}, 3},
		{"cpp explicit undefine", "cpp", version, []string{"-std=c++17", "-U__cplusplus"}, 3},
		{"cpp unspecified", "cpp", version, nil, -1},
		{"cpp draft date", "cpp", version, []string{"-std=c++2b"}, -1},
		{"unknown standard", "cpp", version, []string{"-std=c++17", "-std=unknown"}, -1},
		{"ambiguous arguments", "cpp", version, []string{"-std=c++17", "@flags.txt"}, -1},
		{"c17", "c", cVersion, []string{"-std=gnu17"}, 1},
		{"c99", "c", cVersion, []string{"-std=c99"}, 3},
		{"integer comparisons", "c", level, []string{"-DVALUE=04UL"}, 1},
		{"integer inequality", "c", level, []string{"-DVALUE=5"}, 3},
		{"integer macro tokens", "c", level, []string{"-DVALUE=1+3"}, -1},
		{"defined even if zero", "c", branches, []string{"-DFEATURE=0"}, 1},
		{"last definition", "c", branches, []string{"-UFEATURE", "-D", "FEATURE"}, 1},
		{"last undefinition", "c", branches, []string{"-DFEATURE", "-U", "FEATURE"}, 3},
		{"cpp disabled", "cpp", branches, []string{"-UFEATURE"}, 3},
		{"preprocessor braces", "c", braces, []string{"-U__cplusplus"}, 5},
		{"explicit macro", "c", macro, []string{"-UFEATURE"}, 3},
		{"unknown alternatives", "c", macro, nil, -1},
		{"unknown declaration", "c", "#ifdef FEATURE\nint pick(int);\n#endif\n", nil, -1},
		{"unknown value", "c", "#if FEATURE\nint pick(int);\n#else\nint pick(double);\n#endif\n", []string{"-DFEATURE=other"}, -1},
		{"known and unknown", "c", "#if defined(DISABLED) && UNKNOWN\nint pick(double);\n#elif FLAG || UNKNOWN\nint pick(int);\n#endif\n", []string{"-DFLAG=1", "-UDISABLED"}, 3},
		{"nested", "c", "#if !defined(DISABLED) && (defined(FEATURE) || defined(OTHER))\n#if STATUS\nint pick(int);\n#else\nint pick(double);\n#endif\n#endif\n", []string{"-DFEATURE", "-DSTATUS=0", "-UDISABLED"}, 4},
		{"local values", "c", "#define FEATURE 1\n#if FEATURE\nint pick(int);\n#else\nint pick(double);\n#endif\n", nil, 2},
		{"local undefined", "c", "#undef FEATURE\nint other;\n" + branches, []string{"-DFEATURE"}, 5},
		{"local redefinition", "c", "#undef FEATURE\n#define FEATURE 0\nint other;\n#if FEATURE\nint pick(double);\n#else\nint pick(int);\n#endif\n", []string{"-DFEATURE"}, 6},
		{"unknown redefinition", "c", "#ifdef SYSTEM\n#undef FEATURE\n#endif\n" + branches, []string{"-DFEATURE"}, -1},
		{"inactive redefinition", "c", "#if 0\n#undef FEATURE\n#endif\n" + branches, []string{"-DFEATURE"}, 4},
		{"guard", "c", "#ifndef MY_API_H\n#define MY_API_H\nint pick(int);\n#endif\n", nil, 2},
		{"commented directives", "c", "/* \n#if 0\n*/\nint pick(int);\n/*\n#endif\n*/\n", nil, 3},
		{"opaque body", "c", "#if 0\nif(x) {\n#endif\nint pick(int);\n#if 0\n}\n#endif\n", nil, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			idx := New("/src")
			if err := idx.SetFallbackFlags(tc.flags); err != nil {
				t.Fatal(err)
			}
			header := "file:///src/api.h"
			if tc.lang == "cpp" {
				header += "pp"
			}
			caller := "file:///src/main." + tc.lang
			code := "#include \"" + strings.TrimPrefix(header, "file:///src/") + "\"\nint f(void){return pick(1);}\n"
			for uri, body := range map[string]string{header: tc.header, caller: code} {
				if err := idx.Update(uri, []byte(body)); err != nil {
					t.Fatal(err)
				}
			}
			got := idx.Definition(caller, renamePosition(strings.Split(code, "pick(")[0]))
			if tc.line < 0 {
				if len(got) > 0 {
					t.Fatalf("unexpected target %v", got)
				}
				return
			}
			if len(got) != 1 || got[0].URI != header || int(got[0].Range.Start.Line) != tc.line {
				t.Fatalf("got %v, want line %d", got, tc.line)
			}
		})
	}
}

func TestNativeIncludePriority(t *testing.T) {
	for _, tc := range []struct {
		header string
		flags  []string
		want   string
	}{
		{`"api.h"`, []string{"-Iright"}, "src/api.h"},
		{"<api.h>", []string{"-Iright", "-Ileft"}, "right/api.h"},
		{"<api.h>", []string{"-I", "left", "-Iright"}, "left/api.h"},
		{"<api.h>", []string{"-I../elsewhere"}, ""},
		{"<api.h>", []string{"-I../elsewhere", "-Iright"}, ""},
		{"<api.h>", []string{"-Iabsent"}, ""},
		{"<api.h>", []string{"-std=c17"}, "include/api.h"},
	} {
		idx := New("/p")
		if err := idx.SetFallbackFlags(tc.flags); err != nil {
			t.Fatal(err)
		}
		const root = "file:///p/"
		caller := root + "src/main.c"
		for _, path := range []string{"src/api.h", "left/api.h", "right/api.h", "include/api.h", "../elsewhere/api.h"} {
			uri := protocol.FileURI("/p/" + path)
			if err := idx.Update(uri, []byte("int pick(void);\n")); err != nil {
				t.Fatal(err)
			}
		}
		code := "#include " + tc.header + "\nint f(void){return pick();}\n"
		if err := idx.Update(caller, []byte(code)); err != nil {
			t.Fatal(err)
		}
		got := idx.Definition(caller, renamePosition(strings.Split(code, "pick(")[0]))
		if tc.want == "" && len(got) != 0 || tc.want != "" && (len(got) != 1 || got[0].URI != root+tc.want) {
			t.Errorf("include %s %v: got %v, want %q", tc.header, tc.flags, got, tc.want)
		}
	}
}

func TestNativeFlagInputs(t *testing.T) {
	for _, flags := range [][]string{{"-D"}, {"-U"}, {"-I"}, {"-D1INVALID"}, {"-UNO=0"}, {"-Ibad\rpath"}, {"-D" + strings.Repeat("A", 4097)}, make([]string, 1025)} {
		if err := New().SetFallbackFlags(flags); err == nil {
			t.Errorf("accepted invalid input with %d flag(s)", len(flags))
		}
	}
	raw := indexcache.Key{1}
	for _, flags := range [][]string{{"-std=c17", "@args.rsp", "-Wall"}, {"-Iright"}, {"-DF=1"}} {
		idx := New()
		if err := idx.SetFallbackFlags(flags); err != nil {
			t.Fatal(err)
		}
		if idx.NativeCacheKey("x.ts", raw) != raw || (idx.NativeCacheKey("x.h", raw) != raw) != (flags[0] == "-DF=1") {
			t.Errorf("wrong cache scope for %v", flags)
		}
	}
}

func TestCUnresolvedBranchesDoNotBind(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		want       bool
	}{
		{"uncertain call", "#include \"api.h\"\n#ifdef ENABLED\nint run(void){ return $pick(0); }\n#endif", false},
		{"uncertain include", "#ifdef ENABLED\n#include \"api.h\"\n#endif\nint run(void){ return $pick(0); }", false},
		{"alternate include", "#ifdef ENABLED\n#include \"api.h\"\n#else\n#include \"other.h\"\n#endif\nint run(void){ return $pick(0); }", false},
		{"optional and definite path", "#ifdef ENABLED\n#include \"api.h\"\n#endif\n#include \"wrapper.h\"\nint run(void){ return $pick(0); }", true},
		{"unrelated uncertain include", "#ifdef ENABLED\n#include \"other.h\"\n#endif\n#include \"api.h\"\nint run(void){ return $pick(0); }", true},
		{"conditional field", "#include \"api.h\"\nint run(struct Item x){ return x.$field; }", false},
		{"conditional local", "#include \"api.h\"\nint run(void){\n#ifdef ENABLED\nint pick=1;\n#endif\nreturn $pick(0); }", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const root = "file:///src/"
			files := map[string]string{
				root + "api.h":     "#if !defined(INC_API_H)\n#define INC_API_H\nint pick(int);\nstruct Item {\n#ifdef ENABLED\nint field;\n#endif\nint other;\n};\n#endif\n",
				root + "wrapper.h": "#include \"api.h\"\n",
				root + "other.h":   "int other(void);\n",
				root + "entry.c":   strings.Replace(tc.body, "$", "", 1) + "\n",
			}
			for _, cached := range []bool{false, true} {
				idx := namespaceProject(t, files, cached)
				got := idx.Definition(root+"entry.c", renamePosition(strings.Split(tc.body, "$")[0]))
				if tc.want && (len(got) != 1 || got[0].URI != root+"api.h") || !tc.want && len(got) > 0 {
					t.Errorf("cached=%v unexpected targets %v", cached, got)
				}
			}
		})
	}
}

func TestCUnresolvedCallBlocksPartialRename(t *testing.T) {

	const root = "file:///src/"
	files := map[string]string{root + "api.h": "int pick(void);\n", root + "main.c": "#include \"api.h\"\n#ifdef FEATURE\nint result(void) { return pick(); }\n#endif\n"}
	read := func(uri string) (string, error) { return files[uri], nil }
	for _, cached := range []bool{false, true} {
		idx := namespaceProject(t, files, cached)
		if _, _, edits, err := idx.RenameSites(t.Context(), root+"api.h", protocol.Position{Character: 4}, "choose", read); err == nil {
			t.Errorf("cached=%v ambiguous application renamed %v", cached, edits)
		}
	}
}
