package lexical

import (
	"slices"
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

const completionMain = "/repo/demo.cpp"
const completionHeader = "/repo/api.hpp"

func completeCPPAt(t *testing.T, idx *Index, cache *NativeCompletionCache, header, src string, want ...string) {
	t.Helper()
	before, after, ok := strings.Cut("#include \"api.hpp\"\n"+src, "|")
	if !ok {
		t.Fatal("missing cursor")
	}
	files := map[string]string{completionMain: before + after, completionHeader: header}
	for path, text := range files {
		if err := idx.Update(protocol.FileURI(path), []byte(text)); err != nil {
			t.Fatal(err)
		}
	}
	read := func(path string) []byte { return []byte(files[path]) }
	uri := protocol.FileURI(completionMain)
	at := renamePosition(before)
	caller, api := idx.files[completionMain], idx.files[completionHeader]
	list, handled := idx.CPPComplete(t.Context(), uri, at, read, cache)
	var labels []string
	for _, entry := range list {
		labels = append(labels, entry.Label)
	}
	if !handled || !slices.Equal(labels, want) {
		t.Errorf("got %v (handled %t), want %v", labels, handled, want)
	}
	if caller != idx.files[completionMain] || api != idx.files[completionHeader] {
		t.Fatal("completion replaced an indexed file")
	}
}

func TestCPPCompletionGuard(t *testing.T) {
	const api = "#if FEATURE\nstruct File{void write(); private:int wrong;}; struct Pair{File out;};\n#else\nstruct Pair{int width;};\n#endif\n"
	const use = "void run(){auto p=Pair();p.out.w|();}"
	for _, tc := range []struct {
		name, body, flag string
		want             []string
	}{
		{"same branch", "#if FEATURE\n" + use + "\n#endif", "", []string{"write"}},
		{"else arm", "#if FEATURE\n#else\nvoid run(Pair& p){p.w|;}\n#endif", "", []string{"width"}},
		{"unguarded", use, "", nil},
		{"different branch", "#if OTHER\n" + use + "\n#endif", "", nil},
		{"explicitly off", "#if FEATURE\n" + use + "\n#endif", "-DFEATURE=0", nil},
		{"explicitly on", "#if FEATURE\n" + use + "\n#endif", "-DFEATURE=1", []string{"write"}},
		{"local override", "#undef FEATURE\n#define FEATURE 1\n#if FEATURE\n" + use + "\n#endif", "", nil},
		{"local undef", "#undef FEATURE\n#if FEATURE\n#else\nvoid f(Pair& p){p.w|;}\n#endif", "", nil},
		{"elif branch", "#if FEATURE\n#elif ANOTHER\n" + use + "\n#endif", "", nil},
		{"unrelated condition", "#if FEATURE && EXTRA\n" + use + "\n#endif", "", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			idx := New("/repo")
			if tc.flag != "" {
				if err := idx.SetFallbackFlags([]string{tc.flag}); err != nil {
					t.Fatal(err)
				}
			}
			completeCPPAt(t, idx, &NativeCompletionCache{}, api, tc.body, tc.want...)
		})
	}
}

func TestCPPCompletionGuardEdits(t *testing.T) {
	const h = "#if FEATURE\nstruct String{int data()const;private:int data_;};\n#endif\n"
	const caller = "#if FEATURE\nvoid show(const String& s){s.da|();}\n#endif"
	idx := New("/repo")
	var cache NativeCompletionCache
	completeCPPAt(t, idx, &cache, h, caller, "data")
	completeCPPAt(t, idx, &cache, h, strings.Replace(caller, ".da|", ".dat|", 1), "data")
	completeCPPAt(t, idx, &cache, strings.Replace(h, "data()", "database()", 1), caller, "database")
	completeCPPAt(t, idx, &cache, "", caller)
	completeCPPAt(t, idx, &cache, h, caller, "data")
	completeCPPAt(t, idx, &cache, h, strings.Replace(caller, "s.da|", "missing.da|", 1))
	const choice = "#if PLAT\n#define FEATURE 1\n#else\n#define FEATURE 0\n#endif\n"
	completeCPPAt(t, idx, &cache, h+choice, caller)
	completeCPPAt(t, idx, &cache, choice+h, caller, "data")
}

func TestCPPCompletionAttributeVariants(t *testing.T) {
	const defs = "#if SHARED\n#define VIS(s) __attribute__((visibility(s)))\n#else\n#define VIS(s)\n#endif\n#if WINDOWS\n#define API __declspec(dllexport)\n#elif SHARED\n#define API VIS(\"default\")\n#else\n#define API\n#endif\n"
	const header = "class API Item{private:int load_private;public: int load() const;};"
	const src = "void f(Item& x){x.lo|();}"
	idx := New("/repo")
	var cache NativeCompletionCache
	completeCPPAt(t, idx, &cache, defs+header, src, "load")
	completeCPPAt(t, idx, &cache, strings.Replace(defs, "__attribute__((visibility(s)))", "other {}; struct", 1)+header, src)
	completeCPPAt(t, idx, &cache, strings.Replace(defs, "__declspec(dllexport)", "other {}; struct", 1)+header, src)
	completeCPPAt(t, idx, &cache, defs+"#undef API\n"+header, src)
	completeCPPAt(t, idx, &cache, defs+"#if SOMETIMES\n#undef API\n#endif\n"+header, src)
	completeCPPAt(t, idx, &cache, header+"\n"+defs, src)
	completeCPPAt(t, idx, &cache, "#define API VIS(\"default\")\n"+header+"\n#define VIS(s) __attribute__((visibility(s)))\n", src)
	completeCPPAt(t, idx, &cache, defs+header, src, "load")
}

func TestCPPCompletionNamespaceWrapper(t *testing.T) {
	const open = "#define API namespace real {\n"
	const header = "class API Item{public:int load();};"
	const caller = "void f(Item& i){i.lo|();}"
	idx := New("/repo")
	var cache NativeCompletionCache
	completeCPPAt(t, idx, &cache, open+"#define END }\nAPI\nstruct Item{int load();};\nEND\n", "void f(real::Item& i){i.lo|();}", "load")
	completeCPPAt(t, idx, &cache, open+header, caller)
	completeCPPAt(t, idx, &cache, open+"#undef API\n#define API other {}; struct\n"+header, caller)
	completeCPPAt(t, idx, &cache, open+"#if EXTERNAL\n#define API other {}; struct\n#endif\n"+header, caller)
	completeCPPAt(t, idx, &cache, open+"#undef API\n#define API namespace other {\n#define END }\nAPI\nstruct Item{int load();};\nEND\n", "void f(real::Item& i){i.lo|();}")
	completeCPPAt(t, idx, &cache, open+"#undef API\n#define API nothing\n#define END }\nAPI\nstruct Item{int load();};\nEND\n", "void f(real::Item& i){i.lo|();}")
}

func TestCPPCompletionGuardScope(t *testing.T) {
	const h = "#if FEATURE\nstruct String{int data()const;};\n#endif\n"
	const src = "#if FEATURE\nvoid f(String& s){s.data|();}\n#endif"
	idx := New("/repo")
	var cache NativeCompletionCache
	completeCPPAt(t, idx, &cache, h, src, "data")
	files := map[string]string{completionMain: "#include \"api.hpp\"\n" + strings.ReplaceAll(src, "|", ""), completionHeader: h}
	read := func(path string) []byte { return []byte(files[path]) }
	start, _, _ := strings.Cut(files[completionMain], "data")
	got, _ := idx.CPPQuery(t.Context(), protocol.FileURI(completionMain), renamePosition(start), "textDocument/definition", false, read)
	if got.Resolved || len(got.Locations) != 0 {
		t.Fatalf("completion influenced an unresolved definition: %+v", got)
	}
}
