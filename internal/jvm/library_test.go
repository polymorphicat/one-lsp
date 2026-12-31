package jvm

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/jar"
	"github.com/polymorphicat/one-lsp/internal/testjar"
)

func TestLibraryNavigation(t *testing.T) {
	const kt = `package demo
import ext.Parent as P
import ext.Child
fun show(p: Child) = p.title
class Model : P()
fun inherited(m: Model) = m.title
fun make() = P.make(42)
`
	const java = `package demo;
import static ext.Parent.*;
class App {
    int call() { return make("value"); }
}
`
	const other = "file:///src2/Other.kt"
	idx := workspace(t, map[string]string{userURI: kt, serviceURI: java, other: kt})
	classes := map[string][]byte{
		"ext/Parent.class": testjar.Class("ext/Parent", "java/lang/Object"),
		"ext/Child.class":  testjar.Class("ext/Child", "ext/Parent"),
	}
	for i := 0; i < 100; i++ {
		name := fmt.Sprint("ext/C", i)
		classes[name+".class"] = testjar.Class(name, "java/lang/Object")
	}
	path := filepath.Join(t.TempDir(), "example.jar")
	testjar.Write(t, path, classes)
	cat := jar.New()
	if err := cat.Add(path); err != nil {
		t.Fatal(err)
	}
	idx.SetClasspath("file:///src", cat)
	lib := idx.classpath(userURI)
	const wildcard = "package demo; import ext.*; class Usage { Parent value; }"
	const usage = "file:///src/Usage.java"
	if err := idx.Update(usage, []byte(wildcard)); err != nil {
		t.Fatal(err)
	}
	items := idx.Complete(usage, wildcard, pos(t, wildcard, "Par|ent"))
	if !slices.ContainsFunc(items, func(c Completion) bool { return c.Label == "Parent" && c.Detail == "ext.Parent" }) {
		t.Fatal(items)
	}
	if len(lib.cache) != 0 {
		t.Fatal("eagerly loaded library members")
	}
	if got := idx.Definition(other, pos(t, kt, "P.|make")); len(got) != 0 {
		t.Fatalf("used JAR outside workspace: %v", got)
	}
	for _, tc := range []struct{ uri, src, from, owner, want string }{
		{userURI, kt, "m.|title", "ext.Parent", "|getTitle()"},
		{userURI, kt, "p.|title", "ext.Child", "|getTitle()"},
		{userURI, kt, "P.|make", "ext.Parent", "|make(int arg0)"},
		{serviceURI, java, "return |make", "ext.Parent", "|make(java.lang.String arg0)"},
	} {
		at := pos(t, tc.src, tc.from)
		got := idx.Definition(tc.uri, at)
		if len(got) != 1 || got[0].URI != cat.URI(tc.owner) {
			t.Fatalf("%s -> %+v", tc.from, got)
		}
		l := got[0]
		text, ok := idx.ReadClass(l.URI)
		if !ok || pos(t, text, tc.want) != l.Range.Start || strings.Contains(text, "hidden") {
			t.Fatal(text)
		}
		if h := idx.Hover(tc.uri, at); h == nil || !strings.Contains(h.Contents, "example.jar") {
			t.Fatal(h)
		}
		refs := idx.References(l.URI, l.Range.Start, false)
		if !slices.ContainsFunc(refs, func(r Location) bool { return r.URI == tc.uri && r.Range.Start == at }) {
			t.Fatalf("no refs from %s: %v", tc.from, refs)
		}
	}
	completions := idx.Complete(userURI, kt, pos(t, kt, "p.ti|tle"))
	if !slices.ContainsFunc(completions, func(c Completion) bool { return c.Label == "title" }) {
		t.Fatalf("missing getter: %v", completions)
	}
	for i := 0; i < 100; i++ {
		if _, ok := idx.ReadClass(cat.URI(fmt.Sprint("ext.C", i))); !ok {
			t.Fatal(i)
		}
	}
	if len(lib.cache) != 64 || lib.cache["ext.Parent"] != nil {
		t.Fatal("cache did not evict older classes")
	}
	const parent = "file:///src/Parent.java"
	if err := idx.Update(parent, []byte("package ext; public class Parent { public static String make(int n){return null;} }")); err != nil {
		t.Fatal(err)
	}
	if got := idx.Definition(userURI, pos(t, kt, "P.|make")); len(got) != 1 || got[0].URI != parent {
		t.Fatalf("source failed to shadow dependency: %v", got)
	}
	idx.Remove(parent)
	idx.SetClasspath("file:///src", jar.New())
	if got := idx.Definition(userURI, pos(t, kt, "P.|make")); len(got) > 0 {
		t.Fatalf("stale definition %v", got)
	}
	if _, ok := idx.ReadClass(cat.URI("ext.Parent")); ok {
		t.Fatal("stale virtual document")
	}
}

func TestClasspathShadowingAndStaticReceiver(t *testing.T) {
	const src = `package demo;
import ext.Library;
class App {
  String run(Library lib) {
    Library.getTitle();
    Library.make(1);
    new Library().getTitle();
    return lib.getTitle();
  }
}`
	const duplicate = "file:///another/Library.java"
	idx := workspace(t, map[string]string{serviceURI: src, duplicate: "package ext; public class Library { public void unrelated() {} }"})
	path := filepath.Join(t.TempDir(), "api.jar")
	testjar.Write(t, path, map[string][]byte{"ext/Library.class": testjar.Class("ext/Library", "java/lang/Object")})
	cat := jar.New()
	if err := cat.Add(path); err != nil {
		t.Fatal(err)
	}
	idx.SetClasspath("file:///src", cat)
	idx.SetClasspath("file:///another", jar.New())
	for _, mark := range []string{"|Library.make", "Library.|make", "lib.|getTitle", "Library().|getTitle"} {
		got := idx.Definition(serviceURI, pos(t, src, mark))
		if len(got) != 1 || got[0].URI != cat.URI("ext.Library") {
			t.Errorf("%s -> %v", mark, got)
		}
	}
	if got := idx.Definition(serviceURI, pos(t, src, "Library.|getTitle")); len(got) != 0 {
		t.Errorf("incorrect static call %v", got)
	}
	items := idx.Complete(serviceURI, src, pos(t, src, "Library.|getTitle"))
	labels := map[string]bool{}
	for _, item := range items {
		labels[item.Label] = true
	}
	if !labels["make"] || labels["getTitle"] || labels["unrelated"] {
		t.Errorf("wrong static completion %v", labels)
	}
}

func TestCompiledInterop(t *testing.T) {
	path := os.Getenv("ONE_LSP_FIXTURE")
	if path == "" {
		t.Skip("run integration/test/interop.sh to compile library")
	}
	const kt = `package demo
import library.label
import library.record
import library.transform
fun show(text: String) = text.label()
fun literal() = "test".label()
fun title() = record().title
fun chain() = record().title.label()
fun labels() = record().labels
fun transformList() = transform(listOf("x"))
`
	const java = `package demo;
import library.Box;
import library.TextLibrary;
class Score extends Number implements Comparable<Score> {
    int points() { return 1; }
}
class Client {
    int score(Box<Score> box) { return box.get().points(); }
    Object test(Box<Integer> box) throws Exception {
        TextLibrary.transformValues(null, null);
        TextLibrary.record().setLabels(null);
        return box.convert(null, null);
    }
}
`
	idx := workspace(t, map[string]string{userURI: kt, serviceURI: java})
	cat := jar.New()
	if err := cat.Add(path); err != nil {
		t.Fatal(err)
	}
	idx.SetClasspath("file:///src", cat)
	for _, tc := range []struct{ uri, source, from, file, want string }{
		{userURI, kt, "text.|label", "TextLibrary.kt", "String.|label(prefix: kotlin.String = …): kotlin.String?"},
		{userURI, kt, `"test".|label`, "TextLibrary.kt", "String.|label("},
		{userURI, kt, "record().|title", "Record.kt", "val |title: T"},
		{userURI, kt, "record().|labels", "Record.kt", "var |labels: kotlin.collections.List<T?>"},
		{userURI, kt, "title.|label", "TextLibrary.kt", "String.|label("},
		{userURI, kt, "= |transform(", "TextLibrary.kt", "> |transform(values: kotlin.collections.List<T?>"},
		{serviceURI, java, "TextLibrary.|transformValues", "TextLibrary.java", " |transformValues("},
		{serviceURI, java, "box.|convert", "Box.java", " |convert(java.util.List<? super T> items, R[] prefix) throws java.io.IOException"},
	} {
		t.Run(tc.from, func(t *testing.T) {
			at := pos(t, tc.source, tc.from)
			got := idx.Definition(tc.uri, at)
			if len(got) != 1 || !strings.HasSuffix(got[0].URI, "/library/"+tc.file) {
				t.Fatalf("definition: %+v", got)
			}
			l := got[0]
			text, ok := idx.ReadClass(l.URI)
			if !ok || pos(t, text, tc.want) != l.Range.Start {
				t.Fatalf("%v\n%s", l, text)
			}
			refs := idx.References(l.URI, l.Range.Start, false)
			check := func(uri string, at Position) {
				if !slices.ContainsFunc(refs, func(r Location) bool { return r.URI == uri && r.Range.Start == at }) {
					t.Errorf("missing %v at %v in %+v", uri, at, refs)
				}
			}
			check(tc.uri, at)
			if tc.from == "record().|labels" {
				check(serviceURI, pos(t, java, "record().|setLabels"))
			}
			if strings.Contains(tc.from, "transform") {
				check(serviceURI, pos(t, java, "TextLibrary.|transformValues"))
				check(userURI, pos(t, kt, "= |transform("))
			}
		})
	}
	if got := idx.Definition(serviceURI, pos(t, java, "get().|points")); len(got) != 1 || got[0].URI != serviceURI || got[0].Range.Start != pos(t, java, "int |points()") {
		t.Errorf("generic result: %v", got)
	}
	items := idx.Complete(userURI, kt, pos(t, kt, "text.la|bel"))
	if !slices.ContainsFunc(items, func(it Completion) bool { return it.Label == "label" && strings.Contains(it.Detail, "kotlin.String?") }) {
		t.Errorf("extension not completed: %v", items)
	}
}
func TestModuleClasspathViews(t *testing.T) {
	dir := t.TempDir()
	cat := jar.New()
	var jars []string
	for _, version := range []string{"v1", "v2", "tests"} {
		p := filepath.Join(dir, version+".jar")
		all := map[string][]byte{"ext/Api.class": testjar.Class("ext/Api", "java/lang/Object")}
		for i := 0; i < 40; i++ {
			n := fmt.Sprintf("ext/C%d", i)
			all[n+".class"] = testjar.Class(n, "java/lang/Object")
		}
		testjar.Write(t, p, all)
		if err := cat.Add(p); err != nil {
			t.Fatal(err)
		}
		jars = append(jars, p)
	}
	const src = "package demo; import ext.Api; class Use { Api value; }"
	const root = "file:///src"
	idx := New()
	scopes := map[string]*jar.Catalog{root: cat.View(nil)}
	paths := []string{root + "/one", root + "/two", root + "/two/src/test"}
	for i, path := range paths {
		scopes[path] = cat.View(append([]string{jars[i]}, jars...))
		if err := idx.Update(path+"/Use.java", []byte(src)); err != nil {
			t.Fatal(err)
		}
	}
	idx.SetClasspaths(root, scopes)
	total := 0
	for i, path := range paths {
		uri := path + "/Use.java"
		defs := idx.Definition(uri, pos(t, src, "|Api value"))
		if len(defs) != 1 || defs[0].URI != scopes[path].URI("ext.Api") {
			t.Fatal(path, defs)
		}
		page, ok := idx.ReadClass(defs[0].URI)
		if !ok || !strings.Contains(page, filepath.Base(jars[i])) {
			t.Fatalf("wrong module view: %s", page)
		}
		if refs := idx.References(defs[0].URI, defs[0].Range.Start, false); len(refs) == 0 || slices.ContainsFunc(refs, func(r Location) bool { return r.URI != uri }) {
			t.Errorf("leaked references: %v", refs)
		}
		for n := 0; n < 40; n++ {
			if idx.classpath(uri).load(fmt.Sprint("ext.C", n)) == nil {
				t.Fatal(n)
			}
		}
	}
	for _, path := range paths {
		total += len(idx.classpath(path + "/Use.java").cache)
	}
	if total != 64 || idx.classpath(root+"/twoOther/Use.java").classes.Has("ext.Api") {
		t.Fatalf("budget or scope leak: %d entries", total)
	}
}
