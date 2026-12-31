package server

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/lexical"
	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func TestCSharpOnDemandInputs(t *testing.T) {
	root := t.TempDir()
	entry := filepath.Join(root, "Entry.cs")
	extensions := filepath.Join(root, "Helpers.cs")
	files := map[string]string{
		entry:                           `class Entry { int Use(Retail r)=>r.Discount()+r.Quote("oops")+r.Quote(5); }`,
		filepath.Join(root, "Types.cs"): "public class Retail : IRate { public int Quote(int n)=>n; }",
		filepath.Join(root, "Api.cs"):   "public interface IRate { int Quote(int n); }",
		extensions:                      "public static class Extras { public static int Discount(this IRate r)=>1; }",
	}
	for i := range 40 {
		files[filepath.Join(root, fmt.Sprintf("Other%d.cs", i))] = "class Irrelevant {}"
	}
	q := loadQuery{manifest: newManifest(onDemand), syntax: lexical.New(root), ctx: t.Context(), progress: func(string, int, int) {}}
	for p := range files {
		q.discover(p)
	}
	q.peek = func(p string) ([]byte, error) { return []byte(files[p]), nil }
	q.read = func(p string) {
		if err := q.syntax.Update(fileURI(p), []byte(files[p])); err != nil {
			t.Fatal(err)
		}
		q.mark(p, protocol.Parsed)
	}
	api := filepath.Join(root, "Api.cs")
	w := workspace{languages: []string{"csharp"}, roots: []string{root}, syntax: q.syntax, manifest: q.manifest}
	start := protocol.Position{Character: uint32(strings.Index(files[api], "Quote"))}
	w.prepare(&q, "textDocument/prepareRename", fileURI(api), "", start)
	read := func(uri string) (string, error) { return files[filePath(uri)], nil }
	if name, _, _, err := q.syntax.RenameSites(t.Context(), fileURI(api), start, "", read); err != nil || name != "Quote" || q.loaded != 3 {
		t.Fatalf("cold prepare %q, parsed %d: %v", name, q.loaded, err)
	}
	at := protocol.Position{Character: uint32(strings.Index(files[entry], "Discount"))}
	q.prepareSnapshot("textDocument/definition", entry, at)
	if got := q.syntax.Definition(fileURI(entry), at); len(got) != 1 || got[0].URI != fileURI(extensions) || q.loaded != 4 {
		t.Fatalf("extension lookup %v, parsed %d", got, q.loaded)
	}
	q.diagnosticInputs(entry, at)
	if got := q.syntax.CSharpTypeProblems(t.Context(), fileURI(entry)); len(got) != 1 || q.loaded != 4 {
		t.Fatalf("literal diagnostics %v, parsed %d", got, q.loaded)
	}
	files[entry] = strings.Replace(files[entry], `"oops"`, "3", 1)
	q.read(entry)
	q.diagnosticInputs(entry, at)
	if got := q.syntax.CSharpTypeProblems(t.Context(), fileURI(entry)); len(got) != 0 {
		t.Fatalf("stale diagnostics %v", got)
	}
}

func TestNamespaceCompletionDemand(t *testing.T) {
	root := t.TempDir()
	entry := filepath.Join(root, "Main.cs")
	const code = "class Main { int Run(Retail item) => item.Dis; }"
	files := map[string]string{
		entry:                            code,
		filepath.Join(root, "Retail.cs"): "public class Retail : IRate {}",
		filepath.Join(root, "Api.cs"):    "public interface IRate {}",
		filepath.Join(root, "Money.cs"):  "public static class Extras { public static int Discount(this IRate r)=>1; }",
	}
	for i := range 36 {
		files[filepath.Join(root, fmt.Sprintf("Other%d.cs", i))] = "class Skipped {}"
	}
	q := loadQuery{manifest: newManifest(onDemand), syntax: lexical.New(root), ctx: t.Context(), progress: func(string, int, int) {}}
	for p := range files {
		q.discover(p)
	}
	reads := 0
	q.peek = func(p string) ([]byte, error) { reads++; return []byte(files[p]), nil }
	q.read = func(p string) {
		if err := q.syntax.Update(fileURI(p), []byte(files[p])); err != nil {
			t.Fatal(err)
		}
		q.mark(p, protocol.Parsed)
	}
	q.load(entry)
	at := protocol.Position{Character: uint32(strings.Index(code, "Dis") + 3)}
	check := func() {
		t.Helper()
		q.completeNamespace(entry, code, at)
		items := q.syntax.Complete(fileURI(entry), code, at)
		if len(items) != 1 || items[0].Label != "Discount" || q.loaded != 4 {
			t.Fatalf("got %v after parsing %d files", items, q.loaded)
		}
	}
	check()
	first := reads
	check()
	if reads != first {
		t.Fatal("repeated completion scanned pending files again")
	}
}

func TestCSharpCompletionResultDemand(t *testing.T) {
	root := t.TempDir()
	entry := filepath.Join(root, "Use.cs")
	const code = "class Use { int A()=>Factory.Get().Re; int B()=>Factory.Other().Re; }"
	files := map[string]string{
		entry:                             code,
		filepath.Join(root, "Factory.cs"): "class Factory { public static One Get()=>new(); public static Two Other()=>new(); }",
		filepath.Join(root, "One.cs"):     "class One { public int Result {get;} }",
		filepath.Join(root, "Two.cs"):     "class Two { public int Response {get;} }",
	}
	for i := range 40 {
		files[filepath.Join(root, fmt.Sprintf("Unrelated%d.cs", i))] = "class Unrelated {}"
	}
	q := loadQuery{manifest: newManifest(onDemand), syntax: lexical.New(root), ctx: t.Context(), progress: func(string, int, int) {}}
	for p := range files {
		q.discover(p)
	}
	q.peek = func(p string) ([]byte, error) { return []byte(files[p]), nil }
	q.read = func(p string) {
		if err := q.syntax.Update(fileURI(p), []byte(files[p])); err != nil {
			t.Fatal(err)
		}
		q.mark(p, protocol.Parsed)
	}
	q.load(entry)
	for i, tc := range []struct{ expr, want string }{{"Get().Re", "Result"}, {"Other().Re", "Response"}} {
		at := protocol.Position{Character: uint32(strings.Index(code, tc.expr) + len(tc.expr))}
		q.completeNamespace(entry, code, at)
		items := q.syntax.Complete(fileURI(entry), code, at)
		if q.loaded != i+3 || len(items) != 1 || items[0].Label != tc.want {
			t.Fatalf("%s got %v after loading %d files", tc.expr, items, q.loaded)
		}
	}
}
