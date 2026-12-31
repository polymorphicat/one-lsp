package jvm

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/jar"
	"github.com/polymorphicat/one-lsp/internal/testjar"
)

func TestKotlinImportTargets(t *testing.T) {
	const lib = "file:///src/Lib.kt"
	const api = "package tools.`when`\nclass Engine\ntypealias Motor = Engine\n@SinceKotlin(\"1.1\") public actual typealias Machine = Engine\nfun String.cool() = this\nprivate class Hidden\n"
	const use = "package main\nimport api.Service as Client\nimport tools.`when`.cool\nimport tools.`when`.Motor\nimport tools.`when`.Machine\n" +
		"import absent.Service\nimport tools.`when`.Hidden\nfun use() = Client()\n"
	idx := workspace(t, map[string]string{lib: api, serviceURI: service, userURI: use})
	for _, test := range []struct{ mark, uri, text, decl string }{
		{"import |api", serviceURI, service, "class |Service"},
		{"api.Serv|ice", serviceURI, service, "class |Service"},
		{"as Cl|ient", serviceURI, service, "class |Service"},
		{"= |Client()", serviceURI, service, "class |Service"},
		{"tools.`wh|en`.cool", lib, api, "String.|cool"},
		{"`when`.|cool", lib, api, "String.|cool"},
		{"`when`.|Motor", lib, api, "typealias |Motor"},
		{"`when`.|Machine", lib, api, "typealias |Machine"},
	} {
		p := pos(t, use, test.mark)
		got := idx.Definition(userURI, p)
		if len(got) != 1 || got[0].URI != test.uri || got[0].Range.Start != pos(t, test.text, test.decl) || idx.Hover(userURI, p) == nil {
			t.Errorf("%s -> %v", test.mark, got)
		}
	}
	for _, mark := range []string{"|import api", "absent.|Service", "when`.|Hidden"} {
		if got := idx.Definition(userURI, pos(t, use, mark)); len(got) != 0 {
			t.Errorf("unresolved %s -> %v", mark, got)
		}
	}
	if h := idx.Hover(userURI, pos(t, use, "absent.|Service")); h == nil || !strings.Contains(h.Contents, "Sync Dependencies") {
		t.Fatal("missing dependency guidance", h)
	}
	refs := idx.References(serviceURI, pos(t, service, "class |Service"), false)
	if len(refs) != 2 || refs[0].Range.Start != pos(t, use, "api.|Service") || refs[1].Range.Start != pos(t, use, "= |Client()") {
		t.Fatal(refs)
	}
}

func TestUsedStarImports(t *testing.T) {
	const use = "import api.*\nimport unused.*\nfun use() = Service()\nfun again() = Service()\n"
	idx := workspace(t, map[string]string{serviceURI: service, userURI: use, "file:///src/Unused.kt": "package unused\nclass Other\n"})
	for _, mark := range []string{"import |api", "api.|*"} {
		got := idx.Definition(userURI, pos(t, use, mark))
		if len(got) != 1 || got[0].URI != serviceURI || got[0].Range.Start != pos(t, service, "class |Service") {
			t.Errorf("%s -> %v", mark, got)
		}
	}
	if got := idx.Definition(userURI, pos(t, use, "unused.|*")); len(got) != 0 {
		t.Fatal(got)
	}
}

func TestSourceArchiveNavigation(t *testing.T) {
	const use = "import ext.Parent as P\nimport ext.Parent.make\nval p = P()\n"
	const src = "package ext;\npublic abstract class Parent {\n" +
		" public static int make(String value) { return 2; }\n" +
		" public static String make(int n) { return \"body\"; }\n}\n"
	idx := workspace(t, map[string]string{userURI: use})
	dir := t.TempDir()
	path := filepath.Join(dir, "example.jar")
	testjar.Write(t, path, map[string][]byte{"ext/Parent.class": testjar.Class("ext/Parent", "java/lang/Object")})
	cat := jar.New()
	if err := cat.Add(path); err != nil {
		t.Fatal(err)
	}
	idx.SetClasspath("file:///src", cat)
	at := pos(t, use, "as |P")
	checkSignature := func() {
		t.Helper()
		got := idx.Definition(userURI, at)
		if len(got) != 1 || got[0].URI != cat.URI("ext.Parent") {
			t.Fatalf("expected bytecode fallback: %v", got)
		}
	}
	checkSignature()
	file := filepath.Join(dir, "example-sources.jar")
	testjar.Write(t, file, map[string][]byte{
		"other/Parent.java": []byte("package other; class Parent {}"),
		"ext/Parent.java":   []byte(src),
	})
	// A previously missing source can arrive without rebuilding the index.
	got := idx.Definition(userURI, at)
	if len(got) != 1 || !strings.HasPrefix(got[0].URI, sourcePrefix) || got[0].Range.Start != pos(t, src, "class |Parent") {
		t.Fatal(got)
	}
	loc := got[0]
	text, ok := idx.ReadClass(loc.URI)
	if !ok || text != src {
		t.Fatal(text)
	}
	if refs := idx.References(loc.URI, loc.Range.Start, false); len(refs) != 2 || refs[0].Range.Start != pos(t, use, "ext.|Parent") {
		t.Fatal(refs)
	}
	overloads := idx.Definition(userURI, pos(t, use, "Parent.|make"))
	if len(overloads) != 2 || overloads[0].Range.Start != pos(t, src, "|make(int") || overloads[1].Range.Start != pos(t, src, "|make(String") {
		t.Fatal(overloads)
	}
	if _, ok := idx.ReadClass(loc.URI + "x"); ok {
		t.Fatal("accepted forged source URI")
	}
	// Rebuild a view after eviction, then reject stale or wrong source.
	idx.SetClasspath("file:///src", cat)
	if text, ok := idx.ReadClass(loc.URI); !ok || text != src {
		t.Fatal("could not restore source view")
	}
	for _, invalid := range []string{"package other; class Parent {}", strings.Repeat(" ", 1<<20) + src} {
		testjar.Write(t, file, map[string][]byte{"ext/Parent.java": []byte(invalid)})
		idx.SetClasspath("file:///src", cat)
		checkSignature()
	}
	idx.SetClasspath("file:///src", jar.New())
	if _, ok := idx.ReadClass(loc.URI); ok {
		t.Fatal("resolved source after class was removed")
	}
}

func TestImportIsNotACall(t *testing.T) {
	const lib = "file:///src/Helpers.kt"
	const helper = "package api\nfun greet() = 42\n"
	const src = "import api.greet as hello\nfun call() = hello()\n"
	idx := workspace(t, map[string]string{lib: helper, userURI: src})
	items := idx.PrepareCalls(userURI, pos(t, src, "api.|greet"))
	if len(items) != 1 {
		t.Fatal(items)
	}
	calls := idx.Calls(items[0], true)
	if len(calls) != 1 || calls[0].From.Name != "call" || len(calls[0].Ranges) != 1 || calls[0].Ranges[0].Start != pos(t, src, "= |hello") {
		t.Fatal(calls)
	}
}

func TestJavaWildcardImportTargets(t *testing.T) {
	const use = "package client;\nimport api.*;\nimport static util.Tools.*;\nclass Use { Service x; Service y; int n = answer(); }"
	const tools = "package util; public class Tools { public static int answer() { return 42; } public static int other() {return 1;} }"
	const host = "file:///src/Use.java"
	const lib = "file:///src/Tools.java"
	idx := workspace(t, map[string]string{host: use, lib: tools, serviceURI: service, "file:///src/Unused.java": "package api; public class Unused {}"})
	for _, test := range []struct{ mark, uri, src, want string }{
		{"api.|*", serviceURI, service, "class |Service"},
		{"Tools.|*", lib, tools, "int |answer"},
	} {
		got := idx.Definition(host, pos(t, use, test.mark))
		if len(got) != 1 || got[0].URI != test.uri || got[0].Range.Start != pos(t, test.src, test.want) {
			t.Errorf("%s -> %v", test.mark, got)
		}
	}
}
func TestQualifiedSourceWithoutClasspath(t *testing.T) {
	const use = "package client\nimport api.*\nfun make() = api.Service()\n"
	idx := workspace(t, map[string]string{userURI: use, serviceURI: service})
	got := idx.Definition(userURI, pos(t, use, "api.|Service"))
	if len(got) != 1 || got[0].URI != serviceURI || got[0].Range.Start != pos(t, service, "class |Service") {
		t.Fatalf("qualified Kotlin reference: %v", got)
	}
	if defs := idx.Definition(userURI, pos(t, use, "api.|*")); len(defs) != 0 {
		t.Fatalf("qualified use should not count as a wildcard import: %v", defs)
	}
}
