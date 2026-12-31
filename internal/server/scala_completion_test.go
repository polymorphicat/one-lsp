package server

import (
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func TestScalaOnDemandRelativePackageCompletion(t *testing.T) {
	const path = "/src/domain/sub/Use.scala"
	for _, tc := range []struct {
		pkg  string
		want int
	}{
		{"package domain\npackage sub", 1},
		{"package domain.sub", 0},
	} {
		const line = "object Use { def read(x: Row) = x.re"
		src := tc.pkg + "\nimport model._\n" + line + " }"
		q := jvmCandidateQuery(t, map[string]string{
			path:                          src,
			"/src/domain/model/Row.scala": "package domain.model\ntrait Row { def readField: Int }",
			"/src/irrelevant/Extra.scala": "package irrelevant\ntrait Row { def readWrong: Int }",
		})
		p := protocol.Position{Line: uint32(strings.Count(src, "\n")), Character: uint32(len(line))}
		q.dependencies(path, p)
		if got := q.jvm.Complete(fileURI(path), src, p); len(got) != tc.want || len(got) > 0 && got[0].Label != "readField" || q.loaded > 2 {
			t.Errorf("%q: got %+v, loaded %d", tc.pkg, got, q.loaded)
		}
	}
}
