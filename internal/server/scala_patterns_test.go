package server

import (
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func TestScalaOnDemandPatternAndDiagnostics(t *testing.T) {
	const use = "/src/app/Use.scala"
	const ext = "/src/tools/Formatting.scala"
	const input = `package app
import tools.Extras.*
case class Parcel[A](item: A)
object Use {
 def process(x: Parcel[String]): String = x match {
    case Parcel(content) => content.render(3)
 }
}`
	const api = `package tools
object Extras {
 extension (s: String) def render(times:Int): String = s * times
}`
	files := map[string]string{use: input, ext: api, "/src/other/Other.scala": "package other\nobject Extras"}
	q := jvmCandidateQuery(t, files)
	at := protocol.Position{Line: 5, Character: uint32(strings.Index(strings.Split(input, "\n")[5], "render"))}
	q.dependencies(use, at)
	if hits := q.jvm.Definition(fileURI(use), at); len(hits) != 1 || hits[0].URI != fileURI(ext) || q.loaded != 2 {
		t.Fatalf("hits %+v, loaded %d", hits, q.loaded)
	}
	files[use] = strings.Replace(input, "render(3)", "render(\"oops\")", 1)
	q = jvmCandidateQuery(t, files)
	q.diagnosticInputs(use, protocol.Position{})
	if items := q.jvm.TypeProblems(t.Context(), fileURI(use), []byte(files[use])); len(items) != 1 || items[0].Code != "jvm.argument" || q.loaded != 2 {
		t.Fatalf("items %+v, loaded %d", items, q.loaded)
	}
}
