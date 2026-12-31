package server

import (
	"fmt"
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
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
