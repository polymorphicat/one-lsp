package server

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/golang"
	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func TestGoFunctionDemand(t *testing.T) {
	root := t.TempDir()
	path := func(name string) string { return filepath.Join(root, name) }
	idx := golang.NewSnapshot()
	q := &loadQuery{manifest: newManifest(onDemand), goIndex: idx, ctx: context.Background(), progress: func(string, int, int) {}}
	cfg := func(dir string) {
		idx.Config(path("go.mod"), []byte("module app.dev\ngo 1.24\nrequire dep.dev v0.0.0\nreplace dep.dev => ./"+dir+"\n"))
		q.resetGoGraph()
	}
	cfg("lib")
	const api = "package storage\nfunc Read[T any](a T) T { return a }"
	const call = "package caller\nimport (\"dep.dev/v2\"; _ \"app.dev/dep\")\nvar _ = storage.Read(1)"
	const method = "package method\ntype S struct{}\nfunc (S) Read(){}\nfunc f(s S){ s.Read() }"
	const shadow = "package shadow\nimport x \"dep.dev/v2\"\nvar _ = x.Read(1)\nfunc f(x struct{Read func()}) {x.Read()}"
	files := map[string]string{
		"lib/v2/api.go":           api,
		"lib/v2/sibling.go":       "package storage\nvar _ = Read(2)",
		"lib/v2/api_test.go":      "package storage\nvar _ = Read(3)",
		"lib/v2/external_test.go": "package storage_test\nimport \"dep.dev/v2\"\nvar _ = storage.Read(4)",
		"alt/v2/api.go":           api,
		"app/use.go":              call,
		"dep/dep.go":              "package dep\nimport _ \"app.dev/deep\"",
		"deep/unused.go":          "package deep",
		"assign/use.go":           "package assign\nimport a \"dep.dev/v2\"\nvar Fn = a.Read[int]",
		"dot/use.go":              "package dot\nimport . \"dep.dev/v2\"\nvar _ = Read(5)",
		"shadow/use.go":           shadow,
		"method/use.go":           method,
		"skip/skip.go":            "//go:build nonexisting_go_tag\n\n" + call,
	}
	data := make(map[string]string)
	add := func(name, source string) {
		q.discover(path(name))
		data[path(name)] = source
	}
	for name, source := range files {
		add(name, source)
	}
	for i := 0; i < 530; i++ {
		add(fmt.Sprintf("none/%d.go", i), "package none")
	}
	peeks := 0
	q.peek = func(p string) ([]byte, error) { peeks++; return []byte(data[p]), nil }
	apply := func(p, text string) { q.mark(p, idx.Update(fileURI(p), []byte(text), true)) }
	q.read = func(p string) { apply(p, data[p]) }
	caller, target := path("app/use.go"), path("lib/v2/api.go")
	use := protocol.Position{Line: 2, Character: 16}
	decl := protocol.Position{Line: 1, Character: 5}
	if !q.goFunction(caller, use, false) || !q.pending(path("deep/unused.go")) {
		t.Fatal("ordinary selector traversed unrelated dependency")
	}
	if got := idx.Definition(fileURI(caller), use); len(got) != 1 || got[0].URI != fileURI(target) || got[0].Range.Start != decl {
		t.Fatal(got)
	}
	check := func(p string, at protocol.Position, count int) []protocol.Location {
		t.Helper()
		if !q.goFunction(p, at, true) {
			t.Fatal("expected verified function")
		}
		got := idx.References(fileURI(p), at, false)
		if len(got) != count {
			t.Fatalf("got %d references, want %d: %+v", len(got), count, got)
		}
		for _, item := range got {
			if strings.Contains(item.URI, "/skip/") || strings.Contains(item.URI, "/method/") || strings.Contains(item.URI, "/shadow/") && item.Range.Start.Line != 2 {
				t.Fatalf("unrelated reference: %+v", item)
			}
		}
		return got
	}
	check(target, decl, 7)
	first := peeks
	check(caller, use, 7)
	if first == 0 || peeks != first || q.loaded > len(files) {
		t.Fatalf("peeks %d -> %d, loaded %d", first, peeks, q.loaded)
	}
	apply(caller, "package caller")
	check(target, decl, 6)
	apply(caller, call)
	check(target, decl, 7)
	// A change to replacement paths invalidates previous import resolutions.
	cfg("alt")
	check(target, decl, 2)
	cfg("lib")
	check(target, decl, 7)
	// Newly discovered files invalidate negative scan results. A cancelled
	// attempt must not turn an unfinished scan into a cache hit.
	add("late/use.go", strings.Replace(call, "caller", "late", 1))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	q.ctx = ctx
	peek := q.peek
	q.peek = func(p string) ([]byte, error) { cancel(); return peek(p) }
	q.goFunction(target, decl, true)
	if q.lastSearch != nil {
		t.Fatal("cancelled scan published")
	}
	q.ctx = context.Background()
	q.peek = peek
	got := check(target, decl, 8)
	methodPos := protocol.Position{Line: 2, Character: 9}
	if q.goFunction(path("method/use.go"), methodPos, true) {
		t.Fatal("method selected as package function")
	}
	q.all("go")
	want := idx.ReferencesWithChecks(fileURI(target), decl, false, &golang.ReferenceChecks{})
	if !slices.Equal(got, want) {
		t.Fatalf("selected %+v, exhaustive %+v", got, want)
	}
}

func TestGoMethodReferencesLoadOnlyCandidatePackages(t *testing.T) {
	root := t.TempDir()
	path := func(rel string) string { return filepath.Join(root, rel) }
	uri := func(rel string) string { return fileURI(path(rel)) }
	const lib = "package lib\ntype Row struct{}\nfunc (Row) Select(){}"
	const use = "package caller\nimport \"app.dev/bridge\"\nfunc Run(){ bridge.New().Select() }"
	const other = "package decoy\ntype Row struct{}\nfunc (Row) Select(){}\nfunc f(){ Row{}.Select() }"
	files := map[string]string{
		"lib/a.go":           lib,
		"lib/a_test.go":      "package lib\nfunc TestPick(){ Row{}.Select() }",
		"bridge/type.go":     "package bridge\nimport \"app.dev/lib\"\ntype Box struct{lib.Row}",
		"bridge/new.go":      "package bridge\nfunc New() Box{return Box{}}",
		"caller/use.go":      use,
		"decoy/other.go":     other,
		"other/prefix.go":    "package other\nvar Selectable=1",
		"alias/test_test.go": "package alias_test\nimport x \"app.dev/bridge\"\nfunc TestOne(){ x.New().Select() }",
		"alias/base.go":      "package alias",
	}
	idx := golang.NewSnapshot()
	idx.Config(path("go.mod"), []byte("module app.dev\n"))
	q := &loadQuery{manifest: newManifest(onDemand), goIndex: idx, ctx: t.Context(), progress: func(string, int, int) {}}
	source := map[string]string{}
	add := func(rel, body string) {
		source[path(rel)] = body
		q.discover(path(rel))
	}
	for rel, body := range files {
		add(rel, body)
	}
	for i := range 580 {
		add(fmt.Sprintf("idle/%d.go", i), "package idle\nconst Field = 1")
	}
	apply := func(p, body string) { q.mark(p, idx.Update(fileURI(p), []byte(body), true)) }
	q.read = func(p string) { apply(p, source[p]) }
	peeks := 0
	q.peek = func(p string) ([]byte, error) { peeks++; return []byte(source[p]), nil }
	at := protocol.Position{Line: 2, Character: 11}
	check := func(expected ...string) {
		t.Helper()
		if !q.goReferences(path("lib/a.go"), at) {
			t.Fatal("method fell back to full scan")
		}
		var names []string
		for _, hit := range idx.References(uri("lib/a.go"), at, false) {
			names = append(names, hit.URI)
		}
		for i, n := range expected {
			expected[i] = uri(n)
		}
		slices.Sort(expected)
		if !slices.Equal(names, expected) {
			t.Fatalf("references %v want %v", names, expected)
		}
		if q.loaded >= 20 || !q.pending(path("other/prefix.go")) {
			t.Fatalf("loaded unrelated inputs %d", q.loaded)
		}
	}
	check("alias/test_test.go", "caller/use.go", "lib/a_test.go")
	before := peeks
	check("alias/test_test.go", "caller/use.go", "lib/a_test.go")
	if peeks != before {
		t.Fatalf("rescanned pending sources %d -> %d", before, peeks)
	}
	apply(path("caller/use.go"), "package caller")
	check("alias/test_test.go", "lib/a_test.go")
	apply(path("caller/use.go"), use)
	add("late/in.go", use)
	check("alias/test_test.go", "caller/use.go", "lib/a_test.go", "late/in.go")
	apply(path("bridge/type.go"), "package bridge\ntype Box struct{}")
	check("lib/a_test.go")
	apply(path("bridge/type.go"), files["bridge/type.go"])
	check("alias/test_test.go", "caller/use.go", "lib/a_test.go", "late/in.go")
}
