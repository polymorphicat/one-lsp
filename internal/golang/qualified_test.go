package golang

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func TestQualifiedFunctionMatchesTypedReferences(t *testing.T) {
	const lib = "package storage\nfunc Read[T any](x T) T { return x }\nvar _ = Read(1)"
	const use = `package use
import "app.dev/lib/v2"
var _ = "😀" + storage.Read[string]("ok")
`
	const shadow = `package shadow
import s "app.dev/lib/v2"
var _ = s.Read(2)
func f(s struct{ Read func(int) int }) int { return s.Read(3) }
`
	idx, uri := example(t, map[string]string{
		"go.mod":           "module app.dev\ngo 1.22\n",
		"lib/v2/api.go":    lib,
		"lib/v2/a_test.go": "package storage\nvar _ = Read(0)",
		"lib/v2/b_test.go": "package storage_test\nimport \"app.dev/lib/v2\"\nvar _ = storage.Read(1)",
		"caller/use.go":    use,
		"alias/use.go":     "package alias\nimport alias \"app.dev/lib/v2\"\nvar _ = alias.Read[int]",
		"dot/use.go":       "package dot\nimport . \"app.dev/lib/v2\"\nvar _ = Read(2)",
		"shadow/use.go":    shadow,
		"other/lib.go":     "package storage\nfunc Read(i int) int {return i}",
		"otheruse/use.go":  "package otheruse\nimport \"app.dev/other\"\nvar _ = storage.Read(4)",
		"unrelated/use.go": "package unrelated\nconst Value = 1",
	})
	// Force a false positive in the persisted membership filter.
	unrelated := idx.files[protocol.FilePath(uri("unrelated/use.go"))]
	for i := range unrelated.names {
		unrelated.names[i] = ^uint64(0)
	}
	caller, decl := uri("caller/use.go"), uri("lib/v2/api.go")
	at, start := mark(t, use, "storage.|Read"), mark(t, lib, "func |Read")
	got := idx.References(caller, at, true)
	if len(got) != 8 {
		t.Fatalf("references including declaration: %v", got)
	}
	if defs := idx.Definition(caller, at); len(defs) != 1 || defs[0].URI != decl || defs[0].Range.Start != start {
		t.Fatal("wrong generic declaration", defs)
	}
	for _, path := range []string{"caller/use.go", "alias/use.go", "otheruse/use.go", "unrelated/use.go"} {
		if idx.alreadyChecked(idx.files[protocol.FilePath(uri(path))]) {
			t.Fatalf("unnecessary type check of %s", path)
		}
	}
	other := mark(t, shadow, "return s.|Read")
	if defs := idx.Definition(uri("shadow/use.go"), other); len(defs) != 1 || defs[0].URI != uri("shadow/use.go") || defs[0].Range.Start != mark(t, shadow, "struct{ |Read") {
		t.Fatal("shadowed selector bound to import", defs)
	}
	var checks ReferenceChecks
	want := idx.ReferencesWithChecks(decl, start, true, &checks)
	if !slices.Equal(got, want) || checks.Checked == 0 || !idx.alreadyChecked(idx.files[protocol.FilePath(caller)]) {
		t.Fatalf("qualified references %v, typed references %v, checks %+v", got, want, checks)
	}
}

func TestQualifiedFunctionFollowsEditorVersion(t *testing.T) {
	const lib = "package storage\nfunc Read(){}"
	const caller = "package caller\nimport x \"app.dev/data\"\nfunc use(){ x.Read() }"
	idx, uri := example(t, map[string]string{
		"go.mod": "module app.dev\ngo 1.22\n", "data/lib.go": lib, "use.go": caller,
	})
	doc, decl := uri("use.go"), uri("data/lib.go")
	at := mark(t, lib, "func |Read")
	refs := func() []protocol.Location { return idx.References(decl, at, false) }
	for _, text := range []string{caller, "\n" + caller, strings.Replace(caller, "x.Read()", "x.Read(); x.Read()", 1)} {
		idx.Update(doc, []byte(text), true)
		if got := refs(); len(got) != strings.Count(text, "x.Read()") || got[0].Range.Start != mark(t, text, "x.|Read") {
			t.Fatal("stale references", got)
		}
	}
	const shadow = "package caller\nimport x \"app.dev/data\"\nfunc use(){ x := struct{ Read func() }{}; x.Read() }"
	idx.Update(doc, []byte(shadow), true)
	if got := idx.Definition(doc, mark(t, shadow, "x.|Read")); len(got) != 1 || got[0].URI != doc {
		t.Fatal("local variable did not hide import", got)
	}
	if got := refs(); len(got) != 0 {
		t.Fatal("shadow included", got)
	}
	idx.Update(doc, []byte(caller), false)
	if got := refs(); len(got) != 1 {
		t.Fatal("missing disk reference", got)
	}
	idx.Remove(doc)
	if got := refs(); len(got) != 0 {
		t.Fatal("removed file included", got)
	}
}

func TestCheckInvalidationRespectsTestVariants(t *testing.T) {
	const lib = "package lib\nfunc Read(){}"
	const caller = "package caller\nimport \"app.dev/lib\"\nfunc Use(){ lib.Read() }"
	const main = "package main\nimport \"app.dev/caller\"\nfunc main(){ caller.Use() }"
	idx, uri := example(t, map[string]string{
		"go.mod": "module app.dev\ngo 1.22\n", "lib/lib.go": lib, "caller/c.go": caller,
		"main.go": main, "independent/d.go": "package independent\nconst X = 1",
	})
	unitFor := func(path string) *unit {
		t.Helper()
		u := idx.checkedFile(protocol.FilePath(uri(path)))
		if u == nil {
			t.Fatal("missing unit", path)
		}
		return u
	}
	top, middle, prod, independent := unitFor("main.go"), unitFor("caller/c.go"), unitFor("lib/lib.go"), unitFor("independent/d.go")
	const internal = "package lib\nvar _ = Read"
	const external = "package lib_test\nimport \"app.dev/lib\"\nvar _ = lib.Read"
	idx.Update(uri("lib/in_test.go"), []byte(internal), true)
	idx.Update(uri("lib/out_test.go"), []byte(external), true)
	oldTest := unitFor("lib/in_test.go")
	unitFor("lib/out_test.go")
	idx.Update(uri("lib/in_test.go"), []byte(internal+"\n"), true)
	if unitFor("lib/in_test.go") == oldTest {
		t.Fatal("stale test binding")
	}
	idx.Remove(uri("lib/in_test.go"))
	idx.Remove(uri("lib/out_test.go"))
	if unitFor("main.go") != top || unitFor("caller/c.go") != middle || unitFor("lib/lib.go") != prod {
		t.Fatal("test-only edit evicted production packages")
	}
	idx.Update(uri("lib/lib.go"), []byte("\n"+lib), true)
	if len(idx.packages) != 1 || len(idx.importers) != 0 || unitFor("independent/d.go") != independent {
		t.Fatal("wrong invalidation closure", idx.packages, idx.importers)
	}
	if unitFor("main.go") == top || unitFor("caller/c.go") == middle || unitFor("lib/lib.go") == prod {
		t.Fatal("production edit retained an importer")
	}
	idx.Config(protocol.FilePath(uri("go.mod")), nil)
	if len(idx.importers) != 0 || idx.CheckMemory() != (CheckMemory{}) {
		t.Fatal("check metadata retained after configuration reset", idx.CheckMemory())
	}
}

func TestMissingImportInvalidatedWhenPackageAppears(t *testing.T) {
	const use = "package caller\nimport \"app.dev/newpkg\"\nvar _ = newpkg.Value"
	idx, uri := example(t, map[string]string{"go.mod": "module app.dev\n", "use.go": use})
	pos := mark(t, use, "newpkg.|Value")
	if got := idx.Definition(uri("use.go"), pos); len(got) != 0 {
		t.Fatal("missing package resolved", got)
	}
	file := uri("newpkg/lib.go")
	dir := filepath.Dir(protocol.FilePath(file))
	if len(idx.importers[dir]) == 0 {
		t.Fatal("unresolved lookup was lost")
	}
	idx.Update(file, []byte("package newpkg\nconst Value = 1"), true)
	if got := idx.Definition(uri("use.go"), pos); len(got) != 1 || got[0].URI != file {
		t.Fatal("stale missing package", got)
	}
	idx.Remove(file)
	if len(idx.importers) != 0 || idx.CheckMemory() != (CheckMemory{}) {
		t.Fatal("metadata retained after removing dependency", idx.importers, idx.CheckMemory())
	}
}

func TestSelectorScopes(t *testing.T) {
	const header = "package caller\nimport field \"app.dev/lib\"\n"
	for _, tc := range []struct {
		name, source string
		safe         bool
	}{
		{"sibling loops", "func f(){ for _, field := range xs { use(field) }; for range ys { field.Read() } }", true},
		{"struct member", "func f(){ x := struct{field int}{field: 1}; use(x.field, field.Read()) }", true},
		{"function type", "type Info struct{ Match func(field string) }; var _ = field.Read()", true},
		{"separate function", "func a(field string){}; func b(){ field.Read() }", true},
		{"range", "func f(){ for _, field := range xs { field.Read() } }", false},
		{"closure", "func f(field T){ go func(){ field.Read() }() }", false},
		{"receiver", "func (field T) f(){ field.Read() }", false},
		{"receiver type parameter", "func (x T[field]) f(){ field.Read(x) }", false},
		{"type parameter", "func f[field Reader](r field){ field.Read(r) }", false},
		{"local variable", "func f(){ var field T; field.Read() }", false},
		{"short declaration", "func f(){ if field := get(); ok { field.Read() } }", false},
		{"type switch", "func f(){ switch field := x.(type) { case T: field.Read() } }", false},
		{"select", "func f(){ select {case field := <-ch: field.Read()} }", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := parseSelectors(&source{path: "caller.go"}, []byte(header+tc.source))
			if f == nil {
				t.Fatal("invalid fixture")
			}
			hits, safe := f.selectors("field", "Read")
			if safe != tc.safe || safe && len(hits) != 1 {
				t.Fatalf("safe=%v hits=%d", safe, len(hits))
			}
		})
	}
}

func TestTestDependencyDoesNotEvictProduction(t *testing.T) {
	const helper = "package helper\nconst X = 1"
	idx, uri := example(t, map[string]string{
		"go.mod":           "module app.dev\n",
		"lib/lib.go":       "package lib\nconst X = 1",
		"lib/test_test.go": "package lib\nimport \"app.dev/helper\"\nvar _ = helper.X",
		"helper/x.go":      helper,
		"use.go":           "package caller\nimport \"app.dev/lib\"\nvar _ = lib.X",
	})
	caller := protocol.FilePath(uri("use.go"))
	test := protocol.FilePath(uri("lib/test_test.go"))
	initial, check := idx.checkedFile(caller), idx.checkedFile(test)
	if initial == nil || check == nil {
		t.Fatal("missing checked files")
	}
	idx.Update(uri("helper/x.go"), []byte(helper+"2"), true)
	if idx.checkedFile(caller) != initial || idx.checkedFile(test) == check {
		t.Fatal("test dependency did not stop at the test variant")
	}
}

func TestGoQualifiedFunctionHonorsImportRestrictions(t *testing.T) {
	const api = "package lib\nfunc Run() {}"
	const program = "package main\nfunc Run() {}\nfunc main() {}"
	const allowed = "package child\nimport a \"example.dev/parent/internal/lib\"\nvar _ = a.Run"
	const denied = "package outside\nimport a \"example.dev/parent/internal/lib\"\nvar _ = a.Run"
	const command = "package outside\nimport a \"example.dev/tool\"\nvar _ = a.Run"
	idx, uri := example(t, map[string]string{
		"go.mod":                     "module example.dev\ngo 1.24\n",
		"parent/internal/lib/api.go": api,
		"parent/child/use.go":        allowed,
		"outside/use.go":             denied,
		"commanduser/tool.go":        command,
		"tool/main.go":               program,
		"other/api.go":               api,
	})
	target, tool := uri("parent/internal/lib/api.go"), uri("tool/main.go")
	good, bad, cmd := uri("parent/child/use.go"), uri("outside/use.go"), uri("commanduser/tool.go")
	at := mark(t, allowed, "a.|Run")
	check := func(text string) {
		t.Helper()
		if defs := idx.Definition(good, at); len(defs) != 1 || defs[0].URI != target || defs[0].Range.Start != mark(t, text, "func |Run") {
			t.Fatalf("permitted caller lost binding: %+v", defs)
		}
		if got := idx.References(target, mark(t, text, "func |Run"), false); len(got) != 1 || got[0].URI != good || got[0].Range.Start != at {
			t.Fatalf("references include an invalid import: %+v", got)
		}
	}
	// Check both cold paths before checking any caller with go/types.
	check(api)
	if got := idx.References(tool, mark(t, program, "func |Run"), false); len(got) != 0 {
		t.Fatal("references from import of a command", got)
	}
	for _, tc := range []struct{ doc, source string }{{bad, denied}, {cmd, command}} {
		idx.Update(tc.doc, []byte(tc.source), true)
		if got := idx.Definition(tc.doc, mark(t, tc.source, "a.|Run")); len(got) != 0 {
			t.Fatalf("invalid import yielded a definition: %+v", got)
		}
	}
	idx.Update(target, []byte("\n"+api), true)
	check("\n" + api)
	idx.Remove(target)
	if got := idx.Definition(good, at); len(got) != 0 {
		t.Fatalf("deleted API still resolved: %+v", got)
	}
	idx.Update(target, []byte(api), true)
	check(api)
}
