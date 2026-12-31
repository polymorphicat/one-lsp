package golang

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func TestCompletionKeepsRealNamesContainingCursorMarker(t *testing.T) {
	const text = "package p\nconst OneLspCursorSize = 3\nfunc use(){ _ = One }"
	idx, uri := example(t, map[string]string{"a.go": text})
	items := idx.Complete(uri("a.go"), text, mark(t, text, "= One| }"))
	if len(items) != 1 || items[0].Label != "OneLspCursorSize" {
		t.Fatal(items)
	}
}

func mark(t *testing.T, src, needle string) protocol.Position {
	t.Helper()
	a, b, ok := strings.Cut(needle, "|")
	n := strings.Index(src, a+b)
	if !ok || n < 0 {
		t.Fatal(needle)
	}
	before := src[:n+len(a)]
	return protocol.Position{Line: uint32(strings.Count(before, "\n")), Character: uint32(len(utf16.Encode([]rune(before[strings.LastIndexByte(before, '\n')+1:]))))}
}
func example(t *testing.T, files map[string]string) (*Index, func(string) string) {
	t.Helper()
	root := t.TempDir()
	idx := New()
	uri := func(path string) string { return protocol.FileURI(filepath.Join(root, path)) }
	for path, text := range files {
		p := filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0644); err != nil {
			t.Fatal(err)
		}
		if strings.HasSuffix(path, ".go") {
			idx.Update(uri(path), []byte(text), false)
		} else {
			idx.Config(p, []byte(text))
		}
	}
	return idx, uri
}

func TestNavigationAndEdits(t *testing.T) {
	const lib = `package storage
type Row struct { Title string }
type Box[T any] struct { Value T }
func (b *Box[T]) Get() T { return b.Value }
type Reader interface { Read() Row }
type DB struct{}
func (*DB) Read() Row {return Row{}}
`
	const src = `package main
import s "example.org/lib"
type Other struct{}
func (Other) Get() int{return 1}
func run(b *s.Box[s.Row]) string {
 _ = Other{}.Get()
 _ = "中文😀"; return b.Get().Title
}
`
	idx, uri := example(t, map[string]string{
		"go.work":  "go 1.23\nuse (\n ./a\n ./b\n)\n",
		"a/go.mod": "module example.org/api\n", "a/main.go": src,
		"b/go.mod": "module example.org/lib\n", "b/db.go": lib,
		"b/skip.go": "//go:build imaginary_tag\n\npackage storage\nfunc Hidden(){}",
	})
	a, b := uri("a/main.go"), uri("b/db.go")
	if len(idx.Symbols("", "Hidden")) != 0 || len(idx.packages) != 0 {
		t.Fatal("ignored build constraint or eagerly checked all packages")
	}
	at := mark(t, src, "b.|Get")
	for _, tc := range []struct{ from, to string }{{"s.|Box", "type |Box"}, {"b.|Get", " |Get() T"}, {"Get().|Title", "{ |Title"}} {
		out := idx.Definition(a, mark(t, src, tc.from))
		if len(out) != 1 || out[0].URI != b || out[0].Range.Start != mark(t, lib, tc.to) {
			t.Errorf("%s -> %v", tc.from, out)
		}
	}
	if h := idx.Hover(a, at); h == nil || !strings.Contains(h.Contents, "Row") {
		t.Errorf("hover %v", h)
	}
	refs := idx.References(b, mark(t, lib, " |Get() T"), false)
	if len(refs) != 1 || refs[0].URI != a || refs[0].Range.Start != at {
		t.Errorf("refs: %v", refs)
	}
	impl := idx.Implementations(b, mark(t, lib, "interface { |Read"))
	if len(impl) != 1 || impl[0].Range.Start != mark(t, lib, "(*DB) |Read") {
		t.Errorf("impl %v", impl)
	}
	for _, tc := range []struct{ where, want string }{{"b.G|et", "Get"}, {"Get().Ti|tle", "Title"}, {"s.B|ox", "Box"}, {"return b|.Get", "b"}} {
		got := idx.Complete(a, src, mark(t, src, tc.where))
		if !slices.ContainsFunc(got, func(x protocol.Completion) bool { return x.Label == tc.want }) {
			t.Errorf("%s: %v", tc.where, got)
		}
	}
	funcs := idx.PrepareCalls(a, at)
	if len(funcs) != 1 {
		t.Fatal(funcs)
	}
	calls := idx.Calls(funcs[0], true)
	if len(calls) != 1 || calls[0].From.Name != "run" || calls[0].Ranges[0].Start != at {
		t.Fatal(calls)
	}
	if got := idx.Calls(*calls[0].From, false); len(got) != 2 {
		t.Error(got)
	}
	idx.Update(b, []byte(strings.ReplaceAll(lib, "Get", "Fetch")), true)
	if got := idx.Definition(a, at); len(got) != 0 {
		t.Fatal("stale package", got)
	}
	idx.Update(b, []byte(lib), false)
	if got := idx.Definition(a, at); len(got) != 1 {
		t.Fatal(got)
	}
	idx.Remove(b)
	if len(idx.Definition(a, at)) != 0 {
		t.Fatal("deleted definition")
	}
}
func TestReplaceAndIncompleteSelector(t *testing.T) {
	const src = `package main
import "custom.net/lib"
func run() { lib. }
`
	idx, uri := example(t, map[string]string{"go.mod": "module custom.net/app\nreplace custom.net/lib => ./third/lib\n", "main.go": src, "third/lib/go.mod": "module custom.net/lib\n", "third/lib/a.go": "package lib\nfunc Hello(){};func hidden(){}"})
	items := idx.Complete(uri("main.go"), src, mark(t, src, "lib.| "))
	if len(items) != 1 || items[0].Label != "Hello" {
		t.Fatal(items)
	}
}
func TestStandardLibrary(t *testing.T) {
	const src = `package main
import "strings"
func upper(a string) string { return strings.ToUpper(a) }
`
	idx, uri := example(t, map[string]string{"main.go": src})
	defs := idx.Definition(uri("main.go"), mark(t, src, "strings.|ToUpper"))
	if len(defs) != 1 || !strings.Contains(defs[0].URI, "/src/strings/") {
		t.Fatal(defs)
	}
	if refs := idx.References(defs[0].URI, defs[0].Range.Start, false); len(refs) != 1 || refs[0].URI != uri("main.go") {
		t.Fatal(refs)
	}
	std := defs[0].URI
	idx.Update(std, readFile(protocol.FilePath(std)), true)
	refs := idx.References(std, defs[0].Range.Start, false)
	if !slices.ContainsFunc(refs, func(r protocol.Location) bool { return r.URI == uri("main.go") }) {
		t.Fatal("lost workspace refs from opened stdlib file")
	}
	t.Logf("loaded %d packages", len(idx.packages))
}
func TestTestPackagesAndReplacementReferences(t *testing.T) {
	const lib = `package lib
func Exported() { hidden() }
func hidden() {}
func bad() { helper() }
`
	const tests = `package lib
func helper() { hidden(); Exported() }
`
	const other = `package lib_test
import "new.org/lib"
func Example() { lib.Exported() }
`
	const user = `package app
import "old.org/lib"
func Use() { lib.Exported() }
`
	idx, uri := example(t, map[string]string{
		"go.mod": "module app.org/app\nrequire old.org/lib v1.0.0\nreplace old.org/lib => ./lib\n",
		"app.go": user, "lib/go.mod": "module new.org/lib\n", "lib/main.go": lib,
		"lib/helper_test.go": tests, "lib/other_test.go": other,
	})
	prod, test := uri("lib/main.go"), uri("lib/helper_test.go")
	if refs := idx.Definition(prod, mark(t, lib, "bad() { |helper")); len(refs) != 0 {
		t.Fatal("production code sees test-only declaration", refs)
	}
	at := mark(t, tests, "helper() { |hidden")
	if defs := idx.Definition(test, at); len(defs) != 1 || defs[0].URI != prod || defs[0].Range.Start != mark(t, lib, "func |hidden") {
		t.Fatal("test cannot use private helper", defs)
	}
	if refs := idx.References(test, at, false); len(refs) != 2 {
		t.Fatal("missing production or test reference", refs)
	}
	for _, tc := range []struct {
		path string
		pos  protocol.Position
	}{
		{prod, mark(t, lib, "func |Exported")},
		{test, mark(t, tests, "; |Exported")},
		{uri("app.go"), mark(t, user, "lib.|Exported")},
	} {
		if refs := idx.References(tc.path, tc.pos, false); len(refs) != 3 {
			t.Fatal(tc.path, refs)
		}
	}
}

func TestSessionToolchain(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"shim/bin/go", "sdk/bin/go", "sdk/src/runtime/runtime.go"} {
		file := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(file), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, nil, 0755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("GOROOT", filepath.Join(dir, "daemon"))
	t.Setenv("GOMODCACHE", filepath.Join(dir, "daemon-cache"))
	idx := NewWithToolchain(Toolchain{
		SearchPath: filepath.Join(dir, "shim/bin") + string(os.PathListSeparator) + filepath.Join(dir, "sdk/bin"),
		GoPath:     filepath.Join(dir, "client"),
	})
	if idx.build.GOROOT != filepath.Join(dir, "sdk") || idx.cache != filepath.Join(dir, "client/pkg/mod") {
		t.Fatalf("root %q cache %q", idx.build.GOROOT, idx.cache)
	}
	other := New()
	if other.build.GOROOT != os.Getenv("GOROOT") || other.cache != os.Getenv("GOMODCACHE") {
		t.Fatal("client changed daemon defaults")
	}
	if s := NewSnapshot(); s.build.GOROOT != "" || s.cache != "" {
		t.Fatal("snapshot inherited the daemon SDK")
	}
}

func TestImportPathNavigation(t *testing.T) {
	const use = "package client\nimport alias \"app.dev/data\"\nvar _ = alias.Value\n"
	const lib = "// license\npackage storage\nconst Value = 1\n"
	idx, uri := example(t, map[string]string{
		"go.mod": "module app.dev\n", "main.go": use, "data/data.go": lib,
		"data/ignored_test.go": "package storage_test", "data/skip.go": "//go:build excluded\n\npackage storage",
	})
	at := mark(t, use, "app.dev/|data")
	check := func(src string) {
		t.Helper()
		got := idx.Definition(uri("main.go"), at)
		if len(got) != 1 || got[0].URI != uri("data/data.go") || got[0].Range.Start != mark(t, src, "package |storage") {
			t.Fatalf("import target: %v", got)
		}
	}
	check(lib)
	idx.Update(uri("data/data.go"), []byte("\n"+lib), true)
	check("\n" + lib)
	idx.Remove(uri("data/data.go"))
	if got := idx.Definition(uri("main.go"), at); len(got) > 0 {
		t.Fatalf("deleted target: %v", got)
	}
}
