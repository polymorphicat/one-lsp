package jvm

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/polymorphicat/one-lsp/internal/indexcache"
	"github.com/polymorphicat/one-lsp/internal/indexcache/sqlite"
	"github.com/polymorphicat/one-lsp/internal/jar"
	"github.com/polymorphicat/one-lsp/internal/testjar"
)

// Each | marks the start of an expected edit. Exercise every such location
// as a starting point, including import selectors and references in callers.
func checkRename(t *testing.T, old string, marked map[string]string) {
	t.Helper()
	files := map[string]string{}
	var want []Location
	for path, text := range marked {
		uri := "file:///src/" + path
		files[uri] = strings.ReplaceAll(text, "|", "")
		for line, raw := range strings.Split(text, "\n") {
			var col uint32
			for before, after, ok := strings.Cut(raw, "|"); ok; before, after, ok = strings.Cut(after, "|") {
				if !strings.HasPrefix(after, old) {
					t.Fatalf("expected %s after marker in %s", old, raw)
				}
				col += uint32(len(utf16.Encode([]rune(before))))
				at := Position{Line: uint32(line), Character: col}
				end := at
				end.Character += uint32(len(utf16.Encode([]rune(old))))
				want = append(want, Location{URI: uri, Range: Range{Start: at, End: end}})
			}
		}
	}
	if len(want) == 0 {
		t.Fatal("no expected edits")
	}
	slices.SortFunc(want, compareLocations)
	idx := workspace(t, files)
	for _, site := range want {
		name, span, edits, err := idx.RenameSites(t.Context(), site.URI, site.Range.Start, "")
		if err != nil || name != old || span != site.Range || len(edits) > 0 {
			t.Fatalf("prepare at %v: %q %v %v %v", site, name, span, edits, err)
		}
		name, span, edits, err = idx.RenameSites(t.Context(), site.URI, site.Range.Start, old)
		if err != nil || name != old || span != site.Range || len(edits) > 0 {
			t.Fatalf("no-op at %v: %q %v %v %v", site, name, span, edits, err)
		}
		name, span, edits, err = idx.RenameSites(t.Context(), site.URI, site.Range.Start, "rescaled")
		if err != nil || name != old || span != site.Range || !slices.Equal(edits, want) {
			t.Fatalf("rename from %v: %q %v %v %v, want %v", site, name, span, edits, err, want)
		}
	}
}

func TestRenameBenchmarkFixtures(t *testing.T) {
	checkRename(t, "scale", map[string]string{
		"demo/Helper.java": "package demo;\npublic class Helper { public static int |scale(int n) { return n * 2; } }",
		"demo/Caller.java": "package demo;\npublic class Caller { public int result() { return Helper.|scale(7); } }",
	})
	checkRename(t, "scale", map[string]string{
		"demo/Helper.kt": "package demo\nfun |scale(n: Int): Int = n * 2",
		"demo/Caller.kt": "package demo\nfun result(): Int = |scale(7)",
	})
	checkRename(t, "scale", map[string]string{
		"demo/Helper.scala": "package demo\nobject Helper { def |scale(n: Int): Int = n * 2 }",
		"demo/Caller.scala": "package demo\nobject Caller { def result(): Int = Helper.|scale(7) }",
	})
}

func TestRenameInterop(t *testing.T) {
	checkRename(t, "Box", map[string]string{
		"Box.kt":    "package demo\nclass |Box\n",
		"User.kt":   "package client\nimport demo.|Box as PackageBox\nfun use() = PackageBox()\n",
		"Tool.java": "package client; import demo.|Box; class Tool { |Box test() { return new |Box(); } }",
	})
	checkRename(t, "scale", map[string]string{
		"Helper.java": "package demo; public class Helper { public static int |scale(int n) { return n; } }",
		"Caller.java": `package client;
import demo.Helper;
import static demo.Helper.|scale;
class Caller {
    int run() { String s = "😹 scale"; return |scale(1) + Helper.|scale(2); }
    java.util.function.IntUnaryOperator fn = Helper::|scale; // scale()
}
class Other { int scale(int n) { return n; } int run() { return scale(1); } }`,
		"Wildcard.java": "package other; import static demo.Helper.*; class Wildcard { int use() { return |scale(1); } }",
		"Caller.kt":     "package client\nimport demo.Helper\nimport demo.Helper.|scale as twice\nfun run() = twice(1) + Helper.|scale(2)\n",
		"Caller.scala":  "package client\nimport demo.Helper.{|scale => again}\nobject Caller2 { def run(): Int = again(2) }",
		"More.kt":       "package other\nfun scale(n: Int) = n\nfun more() = scale(1)\n",
	})
	checkRename(t, "scale", map[string]string{
		"Util.kt":          "package demo\nfun |scale(n: Int): Int = n * 2\n",
		"Other.kt":         "package client\nimport demo.|scale\nfun use() = |scale(7)\n",
		"Tool.java":        "package client; import demo.UtilKt; class Tool { int test() { return UtilKt.|scale(3); } }",
		"build.gradle.kts": "import demo.|scale\nval size = |scale(5)\n",
	})
	checkRename(t, "scale", map[string]string{
		"build.gradle.kts":     "fun |scale(n: Int) = n * 2\nval size = |scale(5) // scale\n",
		"sub/build.gradle.kts": "fun scale(n: Int) = n\nval size = scale(5)\n",
	})
}

func TestRenameLocalsAndLabels(t *testing.T) {
	checkRename(t, "n", map[string]string{
		"Helper.java": "class Helper { int run(int |n) { return |n; } int other(int n) { return n; } }",
	})
	checkRename(t, "n", map[string]string{
		"Helper.kt": "package demo\nfun scale(|n: Int) = |n\n",
		"Caller.kt": "package demo\nfun run() { val n = 7; println(scale(|n = n)) }\n",
	})
	checkRename(t, "n", map[string]string{
		"Helper.kt": "fun scale(n: Int) = n\nfun run() { val |n = 7; println(scale(n = |n)) }\n",
	})
	checkRename(t, "n", map[string]string{
		"Helper.scala": "object Helper { def scale(|n: Int): Int = |n; def run(): Unit = { val n = 7; println(scale(|n = n)) } }",
	})
}

func TestRenameRefusesUnsafeEdits(t *testing.T) {
	for _, tc := range []struct{ name, file, src, mark, newName string }{
		{"class move", "Foo.java", "public class Foo {}", "class |Foo", "Bar"},
		{"overload reference", "Foo.java", "class Foo { void run(){} void run(int n){} Runnable job = this::run; }", "void |run()", "compute"},
		{"overridden", "Types.java", "class A { void run(){} } class B extends A { void run(){} }", "void |run()", "calc"},
		{"override", "Types.java", "class A { void run(){} } class B extends A { void run(){} }", "extends A { void |run()", "calc"},
		{"collision", "Lib.kt", "fun run() = 1\nfun calc() = 2", "fun |run", "calc"},
		{"captured", "Lib.kt", "fun run() = 1\nfun use() { val calc = 2; println(run()) }", "fun |run", "calc"},
		{"nested local", "Foo.java", "class Foo { int run(int n){ if(n>0){ int i=3; } return n; } }", "int |n", "i"},
		{"unknown receiver", "Foo.java", "class Foo { void run(){} void use(){ missing.run(); } }", "void |run", "calc"},
		{"comment", "Lib.kt", "fun run() = 1 // run", "// |run", "calc"},
		{"escaped", "Lib.kt", "fun `run`() = 1", "fun `|run", "calc"},
		{"syntax", "Lib.kt", "fun run() = 1\nfun broken(\n", "fun |run", "calc"},
		{"non-file", "Other.kt", "fun run() = 1", "fun |run", "calc"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			uri := "file:///src/" + tc.file
			if tc.name == "non-file" {
				uri = "generated:///src/Other.kt"
			}
			idx := workspace(t, map[string]string{uri: tc.src})
			if _, _, sites, err := idx.RenameSites(t.Context(), uri, pos(t, tc.src, tc.mark), tc.newName); err == nil || len(sites) != 0 {
				t.Fatalf("unsafe edit %v, %v", sites, err)
			}
		})
	}
}

func TestRenameRefusesAliasAndSyntheticSpelling(t *testing.T) {
	const lib = "package demo\nfun scale(n: Int) = n\nclass Value(val amount: Int)\n"
	const use = "package client\nimport demo.scale as twice\nfun run() = twice(2)\n"
	const caller = "import demo.Value; class Caller { int run(Value v) { return v.getAmount(); } }"
	files := map[string]string{userURI: lib, serviceURI: caller, "file:///src/Use.kt": use}
	idx := workspace(t, files)
	for _, tc := range []struct{ uri, mark string }{
		{"file:///src/Use.kt", "as |twice"},
		{"file:///src/Use.kt", "import |demo"},
		{"file:///src/Use.kt", "= |twice("},
		{serviceURI, "v.|getAmount"},
		{userURI, "val |amount"},
	} {
		if _, _, sites, err := idx.RenameSites(t.Context(), tc.uri, pos(t, files[tc.uri], tc.mark), "renamed"); err == nil || len(sites) != 0 {
			t.Fatalf("%s: %v %v", tc.mark, sites, err)
		}
	}
}

func TestRenameRejectsArchiveAndCancellation(t *testing.T) {
	const use = "import ext.Parent\nval p = Parent()\n"
	idx := workspace(t, map[string]string{userURI: use})
	path := filepath.Join(t.TempDir(), "example.jar")
	testjar.Write(t, path, map[string][]byte{"ext/Parent.class": testjar.Class("ext/Parent", "java/lang/Object")})
	cat := jar.New()
	if err := cat.Add(path); err != nil {
		t.Fatal(err)
	}
	idx.SetClasspath("file:///src", cat)
	at := pos(t, use, "ext.|Parent")
	if got := idx.Definition(userURI, at); len(got) != 1 || got[0].URI != cat.URI("ext.Parent") {
		t.Fatal(got)
	}
	if _, _, _, err := idx.RenameSites(t.Context(), userURI, at, ""); err == nil {
		t.Fatal("archive is not editable")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, _, err := idx.RenameSites(ctx, userURI, at, "X"); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestRenameRestoredNamedArgument(t *testing.T) {
	db, err := sqlite.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cache := indexcache.New(db)
	defer cache.Close()
	files := map[string]string{
		"file:///src/Helper.kt":        "package demo\nfun scale(n: Int) = n\n",
		"file:///src/build.gradle.kts": "import demo.scale\nval n = 7\nval total = scale(n = n)\n",
		"file:///src/Other.scala":      "object Other { def scale(n: Int): Int = n; def run(): Unit = { val n = 7; println(scale(n = n)) } }",
	}
	idx := workspace(t, files)
	keys := map[string]indexcache.Key{}
	for uri := range files {
		key := indexcache.For(uri, [32]byte{})
		keys[uri] = key
		idx.Save(uri, cache, key)
	}
	cache.Flush()
	restored := New()
	for uri, key := range keys {
		if !restored.Restore(uri, cache, key) {
			t.Fatalf("restore %s failed", uri)
		}
	}
	for _, uri := range []string{"file:///src/build.gradle.kts", "file:///src/Other.scala"} {
		label := pos(t, files[uri], "scale(|n = n)")
		value := pos(t, files[uri], "scale(n = |n)")
		_, _, sites, err := restored.RenameSites(t.Context(), uri, label, "factor")
		if err != nil || len(sites) != 3 {
			t.Fatalf("%s: %v %v", uri, sites, err)
		}
		for _, site := range sites {
			if site.URI == uri && site.Range.Contains(value) {
				t.Fatalf("edited caller's variable as a label at %v", site)
			}
		}
	}
}
