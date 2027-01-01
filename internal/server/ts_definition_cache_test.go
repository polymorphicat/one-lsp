package server

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	tsbridge "github.com/microsoft/typescript-go/one-lsp-bridge"
	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func TestScriptDefinitionCacheLiveInputs(t *testing.T) {
	for _, lang := range []struct{ name, ext string }{{"typescript", ".ts"}, {"javascript", ".js"}} {
		t.Run(lang.name, func(t *testing.T) {
			root := t.TempDir()
			write := tsGraphWriter(t, root)
			const body = "export class Box { read() {} }"
			const use = "import {Box} from './lib'; new Box().read()"
			const first = "export {Box} from './one'"
			const other = "export {Box} from './two'"
			a, b := write("one"+lang.ext, body), write("two"+lang.ext, body)
			lib := write("lib"+lang.ext, first)
			caller := document{URI: write("main"+lang.ext, use), Text: use, Version: 1}
			s := tsSession(t, root, lang.name)
			s.changeDocument("textDocument/didOpen", params{Document: caller})
			p := params{Document: caller, Position: protocol.Position{Character: uint32(strings.Index(use, "read"))}}
			check := checkTSGraphDefinition(t, s, p)
			check(a)
			editor := s.manifest.tsEditor
			if editor == nil || editor.definitions[0] == nil {
				t.Fatal("no definition retained for the open caller")
			}
			original := editor.definitions[0]
			check(a)
			if editor.definitions[0] != original {
				t.Fatal("unchanged lookup missed")
			}
			v := s.typeView()
			in, _ := v.tsInput(filePath(caller.URI), lang.name == "javascript", use)
			cancelCtx, cancel := context.WithCancel(t.Context())
			cancel()
			in.ctx = cancelCtx
			if original.validInputs(&v, in) {
				t.Fatal("reused canceled query")
			}
			// The forwarded name can bind a new module even though neither the caller
			// nor the previous declaration changed.
			s.changeDocument("textDocument/didOpen", params{Document: document{URI: lib, Version: 1, Text: other}})
			check(b)
			s.changeDocument("textDocument/didOpen", params{Document: document{URI: b, Version: 1, Text: strings.ReplaceAll(body, "read", "edit")}})
			check("")
			s.changeDocument("textDocument/didClose", params{Document: document{URI: b}})
			check(b)
			s.changeDocument("textDocument/didClose", params{Document: document{URI: lib}})
			check(a)
			// A changed file is unavailable until the client submits the new version.
			write("lib"+lang.ext, other)
			check("")
			s.watchedFile(lib, false)
			check(b)
			write("lib"+lang.ext, first)
			s.watchedFile(lib, false)
			check(a)
			s.changeDocument("textDocument/didChange", params{Document: document{URI: caller.URI, Version: 2}, Changes: []struct {
				Text string `json:"text"`
			}{{strings.ReplaceAll(use, ".read", ".edit")}}})
			check("")
			s.changeDocument("textDocument/didClose", params{Document: caller})
			if s.manifest.tsEditor != nil {
				t.Fatal("closed caller retained definitions")
			}
		})
	}
}

func TestScriptDefinitionCacheProjectChanges(t *testing.T) {
	root := t.TempDir()
	write := tsGraphWriter(t, root)
	const src = "import {api} from 'tool'; api.run(1);"
	const base = `{"compilerOptions":{"baseUrl":".","paths":{"tool":["first.ts"]}}}`
	const alt = `{"compilerOptions":{"baseUrl":".","paths":{"tool":["other.ts"]}}}`
	write("tsconfig.json", `{"extends":"./tsconfig.shared.json"}`)
	cfg := write("tsconfig.shared.json", base)
	first := write("first.ts", "export const api={run(x:number){}}")
	other := write("other.ts", "export const api={run(x:number){}}")
	main := document{URI: write("app.ts", src), Version: 1, Text: src}
	s := tsSession(t, root)
	s.changeDocument("textDocument/didOpen", params{Document: main})
	p := params{Document: main, Position: protocol.Position{Character: uint32(strings.Index(src, ".run") + 1)}}
	check := checkTSGraphDefinition(t, s, p)
	check(first)
	if s.manifest.tsEditor == nil || s.manifest.tsEditor.definitions[0] == nil {
		t.Fatal("no cached definition")
	}
	input := s.manifest.tsEditor.definitions[0]
	if _, used := input.inputs[filepath.ToSlash(filePath(cfg))]; !used {
		t.Fatal("missing inherited mapping")
	}
	s.changeDocument("textDocument/didOpen", params{Document: document{URI: cfg, Text: alt, Version: 1}})
	check(other)
	check(other)
	s.changeDocument("textDocument/didClose", params{Document: document{URI: cfg}})
	check(first)
	s.manifest.discover(filepath.Join(root, "new.ts"))
	if s.manifest.tsEditor != nil {
		t.Fatal("cached across new resolution candidate")
	}
	check(first)
	s.manifest.forget(filepath.Join(root, "new.ts"))
	if s.manifest.tsEditor != nil {
		t.Fatal("cached across removal")
	}
}

func TestScriptDefinitionCacheBudget(t *testing.T) {
	var e tsEditor
	for i := range 60 {
		name := fmt.Sprintf("file%d.ts", i)
		in := &tsInput{ctx: t.Context(), loaded: map[string]string{name: "const a=1"}}
		for j := range 70 {
			in.loaded[fmt.Sprintf("%01000d.ts", j)] = "export {}"
		}
		result := tsbridge.MemberResult{Sites: []tsbridge.Site{{Path: name}}}
		e.storeDefinition(in, name, tsbridge.Position{}, result)
		var count, cost int
		for _, d := range e.definitions {
			if d != nil {
				count++
				cost += d.size
			}
		}
		if count == 0 || cost > tsDefinitionCacheBudget {
			t.Fatalf("kept %d items with %d bytes", count, cost)
		}
	}
	first := e.definitions[0]
	if first.active != "file59.ts" {
		t.Fatalf("lost newest query %+v", first.active)
	}
	in := &tsInput{ctx: t.Context(), loaded: map[string]string{"b.ts": "..."}, oversized: true}
	hit := tsbridge.Site{Path: "b.ts"}
	e.storeDefinition(in, "b.ts", tsbridge.Position{}, tsbridge.MemberResult{Sites: []tsbridge.Site{hit}})
	in.oversized = false
	e.storeDefinition(in, "b.ts", tsbridge.Position{}, tsbridge.MemberResult{})
	e.storeDefinition(in, "b.ts", tsbridge.Position{}, tsbridge.MemberResult{Sites: []tsbridge.Site{hit, hit}})
	if e.definitions[0] != first {
		t.Fatal("cached a partial, ambiguous or empty definition")
	}
}
