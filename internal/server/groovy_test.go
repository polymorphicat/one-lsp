package server

import (
	"fmt"
	"slices"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func TestDemandGroovyCandidates(t *testing.T) {
	const api = "/lib/Calc.groovy"
	files := map[string]string{
		api:                     "package demo\nclass Calc { static int scale(int n) { n * 2 } }",
		"/app/Caller.groovy":    "package app\nimport static demo.Calc.scale as twice\ntwice(7)",
		"/app/Use.java":         "package app; import demo.Calc; class Use { int run() { return Calc.scale(7); } }",
		"/app/Generated.groovy": "package app\nclass Derived extends demo.Calc {}",
		"/app/More.groovy":      "package app\nDerived.scale(7)",
		"/app/Other.groovy":     "package app\nclass Other { def run(def a) { a.scale(7) } }",
		"/build.gradle":         "plugins { id 'java' }",
	}
	for i := 0; i < 50; i++ {
		files[fmt.Sprintf("/other/Noise%d.groovy", i)] = fmt.Sprintf("package other\nclass Noise%d {}", i)
	}
	full := jvmCandidateQuery(t, files)
	full.all("jvm")
	q := jvmCandidateQuery(t, files)
	at := protocol.Position{Line: 1, Character: 24}
	if !q.selectCallers(api, at) || q.loaded > 8 {
		t.Fatalf("loaded %d files for Groovy reference search", q.loaded)
	}
	got, want := q.jvm.References(fileURI(api), at, false), full.jvm.References(fileURI(api), at, false)
	if len(want) != 4 || !slices.Equal(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	q = jvmCandidateQuery(t, files)
	for _, tc := range []struct {
		path string
		at   protocol.Position
	}{
		{"/build.gradle", protocol.Position{Character: 11}},
		{"/app/Other.groovy", protocol.Position{Line: 1, Character: 33}},
	} {
		if !q.directJVM(tc.path, tc.at) || len(q.jvm.Definition(fileURI(tc.path), tc.at)) != 0 {
			t.Errorf("dynamic expression requires more sources: %s", tc.path)
		}
	}
	if q.loaded != 2 {
		t.Fatal(q.loaded)
	}
}
