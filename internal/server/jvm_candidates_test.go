package server

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/jvm"
	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func TestScalaCompanionNavigationOverlay(t *testing.T) {
	const use = "package app\nimport lib.Pen\nobject Use { val pen = new Pen }"
	const class = "package lib\nclass Pen"
	const pair = class + "\nobject Pen"
	root := t.TempDir()
	write := func(name, src string) string {
		t.Helper()
		path := filepath.Join(root, name)
		if err := os.WriteFile(path, []byte(src), 0600); err != nil {
			t.Fatal(err)
		}
		return fileURI(path)
	}
	caller, target := write("Use.scala", use), write("Pen.scala", pair)
	write("Other.scala", "package other\nclass Pen\nobject Pen")
	s := &session{workspace: *memoryWorkspace(&Pool{})}
	t.Cleanup(s.close)
	var init params
	init.RootURI = fileURI(root)
	init.Options.Languages = []string{"scala"}
	init.Options.IndexMode = onDemand
	init.Options.DisableCache = true
	if _, failure := s.initialize(init); failure != nil {
		t.Fatal(failure)
	}
	doc := document{URI: caller, Version: 1, Text: use}
	s.changeDocument("textDocument/didOpen", params{Document: doc})
	check := func(at protocol.Position, want ...uint32) {
		t.Helper()
		for _, method := range []string{"textDocument/declaration", "textDocument/definition"} {
			res, err := s.query(request{Method: method}, params{Document: doc, Position: at})
			got, _ := res.([]protocol.Location)
			if err != nil || len(got) != len(want) {
				t.Fatalf("%s at %v: got %v %v, want lines %v", method, at, got, err, want)
			}
			for _, line := range want {
				if !slices.ContainsFunc(got, func(l protocol.Location) bool { return l.URI == target && l.Range.Start.Line == line }) {
					t.Fatalf("%s at %v: missing line %d of %s in %v", method, at, line, target, got)
				}
			}
		}
	}
	selector := protocol.Position{Line: 1, Character: 11}
	check(selector, 1, 2)
	check(protocol.Position{Line: 2, Character: 27}, 1)
	if s.manifest.loaded != 2 {
		t.Fatalf("direct import loaded %d files", s.manifest.loaded)
	}
	s.changeDocument("textDocument/didOpen", params{Document: document{URI: target, Version: 1, Text: pair}})
	edit := params{Document: document{URI: target, Version: 2}}
	edit.Changes = []struct {
		Text string `json:"text"`
	}{{class}}
	s.changeDocument("textDocument/didChange", edit)
	check(selector, 1)
	s.changeDocument("textDocument/didClose", params{Document: document{URI: target}})
	check(selector, 1, 2)
}

func jvmCandidateQuery(t *testing.T, files map[string]string) *loadQuery {
	t.Helper()
	q := &loadQuery{
		manifest: newManifest(onDemand),
		jvm:      jvm.New(),
		progress: func(string, int, int) {},
		peek:     func(p string) ([]byte, error) { return []byte(files[p]), nil },
	}
	q.read = func(p string) {
		if err := q.jvm.Update(fileURI(p), []byte(files[p])); err != nil {
			t.Fatal(err)
		}
		q.mark(p, protocol.Parsed)
	}
	for p := range files {
		q.discover(p)
	}
	return q
}

func TestDemandKotlinCallOutsidePackageDirectory(t *testing.T) {
	const caller = "/app/Use.kt"
	const target = "/generated/Other.kt"
	files := map[string]string{
		caller: "package api\nfun use() = parse(1)",
		target: "package api\nfun parse(n: Int) = n",
	}
	for i := 0; i < 40; i++ {
		files[fmt.Sprintf("/app/Noise%d.kt", i)] = "package api\nclass Noise"
	}
	q := jvmCandidateQuery(t, files)
	at := protocol.Position{Line: 1, Character: 12}
	if !q.directJVM(caller, at) || q.loaded != 2 {
		t.Fatalf("wanted just caller and target, loaded %d", q.loaded)
	}
	if loc := q.jvm.Definition(fileURI(caller), at); len(loc) != 1 || loc[0].URI != fileURI(target) {
		t.Fatalf("wrong definition: %+v", loc)
	}
	peek := q.peek
	q.peek = func(p string) ([]byte, error) {
		t.Fatalf("re-read %s on identical definition query", p)
		return nil, nil
	}
	if !q.directJVM(caller, at) {
		t.Fatal("repeated direct query missed")
	}
	q.peek = peek
	if !q.selectCallers(caller, at) || q.lastSearch == nil || !q.lastSearch.ready || len(q.lastSearch.hints) == 0 {
		t.Fatal("forward lookup incorrectly marked the reverse lookup complete")
	}
	// A new overload with the same arity needs the regular dependency walk.
	const other = "/other/More.kt"
	files[other] = "package api\nfun parse(x: String) = x"
	q.discover(other)
	if q.directJVM(caller, at) {
		t.Fatal("overload added after first lookup was ignored")
	}
}

func TestDemandScalaTypeAndCompanionMatchCompleteIndex(t *testing.T) {
	const target = "/api/Types.scala"
	files := map[string]string{
		target:           "package api\nclass Widget\nobject Widget",
		"/app/Run.scala": "package app\nimport api.{Widget => W}\nobject Run { val value: W = new W(); val companion = W }",
		"/app/Use.java":  "package app; import api.Widget; class Use { Widget value; }",
	}
	for i := 0; i < 40; i++ {
		files[fmt.Sprintf("/module%d/Run.scala", i)] = fmt.Sprintf("package example%d\nobject Run", i)
	}
	full := jvmCandidateQuery(t, files)
	full.all("jvm")
	q := jvmCandidateQuery(t, files)
	for _, at := range []protocol.Position{{Line: 1, Character: 6}, {Line: 2, Character: 7}} {
		if !q.selectCallers(target, at) || q.loaded != 3 {
			t.Fatalf("type search expanded to %d files", q.loaded)
		}
		got := q.jvm.References(fileURI(target), at, false)
		want := full.jvm.References(fileURI(target), at, false)
		if len(want) == 0 || !slices.Equal(got, want) {
			t.Fatalf("at %+v got %+v, want %+v", at, got, want)
		}
	}
}
