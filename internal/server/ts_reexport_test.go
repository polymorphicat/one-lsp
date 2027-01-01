package server

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	"github.com/polymorphicat/one-lsp/internal/syntax"
)

func TestECMAWildcardCallersOnDemand(t *testing.T) {
	for _, lang := range []struct{ name, ext string }{{"typescript", ".ts"}, {"javascript", ".js"}} {
		t.Run(lang.name, func(t *testing.T) {
			root := t.TempDir()
			write := tsGraphWriter(t, root)
			for i := 0; i < 40; i++ {
				write(fmt.Sprintf("noise%d%s", i, lang.ext), "export function run() {}")
			}
			const body = "export function run() {}"
			const api = "export * from './provider.js'; export * from './sibling.js'"
			const use = "import {run} from './api.js';\nrun();\nfunction other(run) {run()}"
			provider := write("provider"+lang.ext, body)
			second := write("sibling"+lang.ext, "export const value = 1")
			write("api"+lang.ext, api)
			caller := write("main"+lang.ext, use)
			s := tsSession(t, root, lang.name)
			s.ctx = t.Context()
			call := params{Document: document{URI: caller}, Position: protocol.Position{Line: 1}}
			decl := params{Document: document{URI: provider}, Position: protocol.Position{Character: uint32(strings.Index(body, "run"))}}
			check := checkTSGraphDefinition(t, s, call)
			refs := func(n int) {
				t.Helper()
				reply, failure := s.query(request{Method: "textDocument/references"}, decl)
				if failure != nil {
					t.Fatal(failure)
				}
				got := reply.([]protocol.Location)
				if len(got) != n || n == 2 && (got[0].URI != caller || got[1].URI != caller || got[1].Range.Start != call.Position) {
					t.Fatalf("expected %d callers, got %v", n, got)
				}
			}
			// Discover the sibling and the caller before opening any document.
			refs(2)
			check(provider)
			edit := document{URI: second, Version: 1, Text: body}
			s.changeDocument("textDocument/didOpen", params{Document: edit})
			refs(0)
			check("")
			s.changeDocument("textDocument/didClose", params{Document: edit})
			check(provider)
			refs(2)
			edit = document{URI: provider, Version: 1, Text: "export function gone() {}"}
			s.changeDocument("textDocument/didOpen", params{Document: edit})
			check("")
			s.changeDocument("textDocument/didClose", params{Document: edit})
			check(provider)
			refs(2)
		})
	}
}

func TestECMAAnonymousDefaultDefinition(t *testing.T) {
	for _, lang := range []struct{ name, ext string }{{"typescript", ".ts"}, {"javascript", ".js"}} {
		t.Run(lang.name, func(t *testing.T) {
			root := t.TempDir()
			write := tsGraphWriter(t, root)
			const source = "/*🍐*/ export default () => 1;"
			const use = "import show from './model.js';\nshow /* call */ ();\nconst callback = show;\nfunction inside(show) { show() }"
			provider := write("model"+lang.ext, source)
			caller := write("main"+lang.ext, use)
			s := tsSession(t, root, lang.name)
			s.ctx = t.Context()
			p := params{Document: document{URI: caller}, Position: protocol.Position{Line: 1}}
			where := func(at protocol.Position, src, marker string) {
				t.Helper()
				args := p
				args.Position = at
				answer, e := s.query(request{Method: "textDocument/definition"}, args)
				if e != nil {
					t.Fatal(e)
				}
				got := answer.([]protocol.Location)
				if marker == "" && len(got) == 0 {
					return
				}
				if marker == "" || len(got) != 1 || got[0].URI != provider || got[0].Range.Start != syntax.Positions([]byte(src))(strings.Index(src, marker)) {
					t.Fatalf("default %q at %v: wanted %q, got %v", src, at, marker, got)
				}
			}
			where(p.Position, source, "()")
			where(protocol.Position{Line: 2, Character: 17}, source, "export")
			checkRefs := func(want bool) {
				t.Helper()
				reply, e := s.query(request{Method: "textDocument/references"}, p)
				if e != nil {
					t.Fatal(e)
				}
				got := reply.([]protocol.Location)
				if !want && len(got) == 0 {
					return
				}
				if !want || len(got) != 3 || got[0].URI != caller || got[1].Range.Start != p.Position || got[2].Range.Start.Line != 2 {
					t.Fatalf("anonymous references: %v", got)
				}
			}
			checkRefs(true)
			for _, tc := range []struct{ body, want string }{
				{"export default function () {}", "export"},
				{"export default class {}", "export"},
				{"export default { label: 'ok' };", "export"},
				{"export default function named() {}", "named"},
				{"export default missing", ""},
				{"export default 1; export default () => 2", ""},
				{"export const value = 1", ""},
			} {
				doc := document{URI: provider, Version: 1, Text: tc.body}
				s.changeDocument("textDocument/didOpen", params{Document: doc})
				where(p.Position, tc.body, tc.want)
				checkRefs(tc.want != "")
				s.changeDocument("textDocument/didClose", params{Document: doc})
				where(p.Position, source, "()")
			}
			if err := os.Remove(filePath(provider)); err != nil {
				t.Fatal(err)
			}
			s.watchedFile(provider, true)
			where(p.Position, "", "")
			checkRefs(false)
		})
	}
}
