package server

import (
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	"github.com/polymorphicat/one-lsp/internal/syntax"
)

func TestJavaScriptDestructuredStaticReferences(t *testing.T) {
	const model = "class Store { static keep(value) { return value } }\nmodule.exports = Store"
	const caller = "const { keep } = require('./model');\n/* 🌳 */ keep(1); keep(2);\nfunction use(keep) {keep(3)}"
	root := t.TempDir()
	write := tsGraphWriter(t, root)
	target := write("model.js", model)
	use := write("caller.js", caller)
	write("other.js", model)
	write("wrong.js", "const {keep} = require('./other'); keep(1)")
	write("shadow.js", "function use(require) { const {keep} = require('./model'); keep(1) }")
	write("mutated.js", "let {keep} = require('./model'); keep = () => {}; keep(1)")
	write("repeated.js", "delete require('./model.js').keep; require('./model').keep(1)")
	write("inlineShadow.js", "function use(require) { require('./model').keep(1) }")
	s := tsSession(t, root, "javascript")
	declaration := params{Document: document{URI: target}, Position: syntax.Positions([]byte(model))(strings.Index(model, "keep"))}
	pos := syntax.Positions([]byte(caller))
	invocation := params{Document: document{URI: use}, Position: pos(strings.Index(caller, "keep(1)"))}
	for _, p := range []params{declaration, invocation} {
		for _, include := range []bool{false, true} {
			p.Context.IncludeDeclaration = include
			refs, failure := s.query(request{Method: "textDocument/references"}, p)
			if failure != nil {
				t.Fatal(failure)
			}
			got := refs.([]protocol.Location)
			want := map[protocol.Location]bool{}
			for _, token := range []string{"keep(1)", "keep(2)"} {
				start := strings.Index(caller, token)
				want[protocol.Location{URI: use, Range: protocol.Range{Start: pos(start), End: pos(start + len("keep"))}}] = true
			}
			if include {
				end := declaration.Position
				end.Character += uint32(len("keep"))
				want[protocol.Location{URI: target, Range: protocol.Range{Start: declaration.Position, End: end}}] = true
			}
			for _, site := range got {
				if !want[site] {
					t.Fatalf("%s include=%v: unexpected static reference %v", p.Document.URI, include, site)
				}
				delete(want, site)
			}
			if len(want) != 0 {
				t.Fatalf("%s include=%v: missing calls %v, got %v", p.Document.URI, include, want, got)
			}
		}
	}
}
