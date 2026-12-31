package lexical

import (
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

// ^ marks the identifier under the cursor. @ marks the only valid destination.
// Keep the unused same-named header loaded, even for unresolved requests.
func TestCVisibleDeclarations(t *testing.T) {
	for _, tc := range []struct{ label, header, source string }{
		{"tag is not a function", "struct Item { int n; };", "int main(void){return ^Item();}"},
		{"function is not a tag", "int Item(void);", "int use(struct ^Item *x){return 0;}"},
		{"tag beside function", "int Item(void);\nstruct @Item { int n; };", "int use(struct ^Item *x){return x->n;}"},
		{"function beside tag", "int @Item(void);\nstruct Item { int n; };", "int use(void){return ^Item();}"},
		{"typedef name", "typedef struct Item { int n; } @Item;", "int use(^Item *x){return x->n;}"},
		{"typedef tag", "typedef struct @Item { int n; } Item;", "int use(struct ^Item *x){return x->n;}"},
		{"same name different record kind", "struct Item { int n; };", "int use(union ^Item *x){return 0;}"},
		{"later local", "int @Item(void);", "int use(void){int value=^Item(); int Item=4; return value+Item;}"},
		{"later local only", "", "int use(void){int value=^Item(); int Item=4; return value+Item;}"},
		{"nearer variable", "int Item(void);", "int use(void){int @Item=4; return ^Item;}"},
		{"disabled function", "#if 0\nint Item(void);\n#endif", "int use(void){return ^Item();}"},
		{"disabled import", "#if (0)\n#include \"other/api.h\"\n#endif", "int use(void){return ^Item();}"},
		{"active alternative", "#if 0\n#include \"other/api.h\"\n#else\nint @Item(void);\n#endif", "int use(void){return ^Item();}"},
		{"nested direct conditions", "#if 0\nint Item(void);\n#elif 1\n#if 0\nint Item(int);\n#else\nint @Item(void);\n#endif\n#else\nint Item(double);\n#endif", "int use(void){return ^Item();}"},
		{"disabled macro", "#if 0\n#define Item 42\n#endif", "int use(void){return ^Item;}"},
		{"known macro alternative", "#if 0\n#define Item 0\n#elif 1\n#define @Item 1\n#else\n#define Item 2\n#endif", "int use(void){return ^Item;}"},
		{"disabled field", "struct S {\n#if 0\nint Item;\n#endif\nint other;\n};", "int use(struct S row){return row.^Item;}"},
		{"withdrawn macro", "#define Item 2\n#undef Item", "int use(void){return ^Item;}"},
		{"withdrawn included macro", "#define Item 2", "#undef Item\nint use(void){return ^Item;}"},
		{"macro still active", "#define @Item 2", "int use(void){return ^Item;}\n#undef Item"},
		{"later include", "int unrelated(void);", "int use(void){return ^Item();}\n#include \"other/api.h\""},
	} {
		t.Run(tc.label, func(t *testing.T) {
			idx := New("/src")
			const caller = "file:///src/main.c"
			files := map[string]string{
				caller:                    "#include \"api.h\"\n" + tc.source + "\n",
				"file:///src/api.h":       tc.header + "\n",
				"file:///src/other/api.h": "int Item(void);\n",
			}
			var want protocol.Location
			var at protocol.Position
			for uri, text := range files {
				if before, _, ok := strings.Cut(text, "@"); ok {
					want = protocol.Location{URI: uri, Range: protocol.Range{Start: renamePosition(before), End: renamePosition(before + "Item")}}
				}
				text = strings.ReplaceAll(text, "@", "")
				if before, _, ok := strings.Cut(text, "^"); ok {
					at = renamePosition(before)
				}
				text = strings.ReplaceAll(text, "^", "")
				if err := idx.Update(uri, []byte(text)); err != nil {
					t.Fatal(err)
				}
			}
			got := idx.Definition(caller, at)
			if want.URI == "" {
				if len(got) != 0 {
					t.Fatalf("wrong target %v", got)
				}
			} else if len(got) != 1 || got[0] != want {
				t.Fatalf("got %v, want %v", got, want)
			}
		})
	}
}

func TestCInactiveBranchesDoNotDiagnoseOrComplete(t *testing.T) {
	const api = "file:///src/api.h"
	const caller = "file:///src/use.c"
	const header = `#if 0
int pick(int);
#endif
struct Pair {
#if 0
int obsolete;
#else
int open;
#endif
};
`
	const code = `#include "api.h"
int read(struct Pair value) { return pick("ok") + value.o; }`
	idx := New("/src")
	if err := idx.Update(api, []byte(header)); err != nil {
		t.Fatal(err)
	}
	if err := idx.Update(caller, []byte(code)); err != nil {
		t.Fatal(err)
	}
	read := func(string) []byte { return []byte(header) }
	if d := idx.NativeTypeProblems(t.Context(), caller, []byte(code), read); len(d) != 0 {
		t.Errorf("disabled diagnostic %v", d)
	}
	before, _, _ := strings.Cut(code, "; }")
	got, handled := idx.CCompletion(t.Context(), caller, code, renamePosition(before), read, &NativeCompletionCache{})
	if !handled || len(got) != 1 || got[0].Label != "open" {
		t.Errorf("completion: %v, %v", got, handled)
	}
}

// A same-named internal function in a different translation unit does
// not prevent rename. Reject it once an includer can see both definitions.
func TestCStaticHeaderRenameIsolation(t *testing.T) {
	const root = "file:///src/"
	const header = "static inline int scale(int n) { return n * 2; }"
	const use = "#include \"helper.h\"\nint result(void) { return scale(7); }"
	files := map[string]string{"a/helper.h": header, "b/helper.h": header, "a/caller.c": use, "b/caller.c": use}
	idx := New("/src")
	read := func(uri string) (string, error) { return files[strings.TrimPrefix(uri, root)], nil }
	update := func(name, body string) {
		files[name] = body
		if err := idx.Update(root+name, []byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	for name, text := range files {
		update(name, text)
	}
	for _, from := range []string{"a/caller.c", "a/helper.h", "b/caller.c", "b/helper.h"} {
		content := files[from]
		_, _, edits, err := idx.RenameSites(t.Context(), root+from, renamePosition(content[:strings.Index(content, "scale")]), "adjust", read)
		if err != nil || len(edits) != 2 || edits[0].URI != root+from[:2]+"caller.c" || edits[1].URI != root+from[:2]+"helper.h" {
			t.Errorf("rename from %s: %v, %v", from, edits, err)
		}
	}
	update("wrapper.h", "#include \"a/helper.h\"\n")
	for _, body := range []string{"#include \"wrapper.h\"\n#include \"b/helper.h\"\n", "#define SELECTED \"b/helper.h\"\n#include SELECTED\n#include \"wrapper.h\"\n",
		"#include \"missing.h\"\n#include \"wrapper.h\"\n"} {
		update("both.c", body)
		_, _, edits, err := idx.RenameSites(t.Context(), root+"a/helper.h", renamePosition(header[:strings.Index(header, "scale")]), "adjust", read)
		if err == nil || len(edits) != 0 {
			t.Fatalf("unsafe rename with %s: %v", body, edits)
		}
	}
}
