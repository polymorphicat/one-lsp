package server

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func TestTypeScriptExtendedConfigVersions(t *testing.T) {
	root := t.TempDir()
	const text = "import {api} from '@lib/types'; api.use('wrong');"
	const base = `{"compilerOptions":{"baseUrl":"../lib","paths":{"@lib/*":["num/*"]}}}`
	const alternate = `{"compilerOptions":{"baseUrl":"../lib","paths":{"@lib/*":["str/*"]}}}`
	config := filepath.Join(root, "settings", "tsconfig.base.json")
	for name, src := range map[string]string{
		"app/main.ts":                   text,
		"app/tsconfig.json":             `{"extends":"../settings/tsconfig.alias.json"}`,
		"settings/tsconfig.alias.json":  "{// JSONC\n\"extends\":\"./tsconfig.base\",}",
		"settings/tsconfig.base.json":   base,
		"settings/tsconfig.unused.json": `{"compilerOptions":{"noCheck":true}}`,
		"lib/num/types.ts":              "export declare const api:{amount:number; use(value:number):void};",
		"lib/str/types.ts":              "export declare const api:{label:string; use(value:string):void};",
	} {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(src), 0600); err != nil {
			t.Fatal(err)
		}
	}
	main := document{URI: fileURI(filepath.Join(root, "app", "main.ts")), Version: 1, Text: text}
	position := protocol.Position{Character: uint32(strings.Index(text, ".use") + 1)}
	validate := func(s *session, numeric bool) {
		t.Helper()
		query := params{Document: main, Position: position}
		report, failure := s.query(request{Method: "textDocument/diagnostic"}, query)
		if failure != nil {
			t.Fatal(failure)
		}
		items := report.(obj)["items"].([]protocol.Diagnostic)
		if numeric && (len(items) != 1 || items[0].Code != "TS2345") || !numeric && len(items) != 0 {
			t.Fatalf("numeric %v: %v", numeric, report)
		}
		completed, failure := s.query(request{Method: "textDocument/completion"}, query)
		if failure != nil {
			t.Fatal(failure)
		}
		candidates := completed.([]protocol.Completion)
		has := func(name string) bool {
			return slices.ContainsFunc(candidates, func(c protocol.Completion) bool { return c.Label == name })
		}
		if has("amount") != numeric || has("label") == numeric || !has("use") {
			t.Fatalf("numeric %v: %v", numeric, candidates)
		}
	}
	a, b := tsSession(t, root), tsSession(t, root)
	for _, s := range []*session{a, b} {
		s.changeDocument("textDocument/didOpen", params{Document: main})
		validate(s, true)
	}
	previous := a.manifest.lastTS
	validate(a, true)
	if previous == nil || previous != a.manifest.lastTS {
		t.Fatal("inherited config prevented cache hit")
	}
	if _, used := previous.inputs[filepath.ToSlash(config)]; !used {
		t.Fatal("missing config digest")
	}
	if _, used := previous.inputs[filepath.ToSlash(filepath.Join(root, "settings", "tsconfig.unused.json"))]; used {
		t.Fatal("unrelated config read")
	}
	p := params{Document: document{URI: fileURI(config), Version: 1, Text: alternate}}
	a.changeDocument("textDocument/didOpen", p)
	validate(a, false)
	validate(b, true)
	change := func(version int, src string) {
		p.Document.Version = version
		p.Changes = []struct {
			Text string `json:"text"`
		}{{src}}
		a.changeDocument("textDocument/didChange", p)
	}
	change(2, base)
	validate(a, true)
	change(3, alternate)
	change(2, base)
	validate(a, false)
	a.changeDocument("textDocument/didClose", p)
	validate(a, true)

	if err := os.WriteFile(config, []byte(alternate), 0600); err != nil {
		t.Fatal(err)
	}
	view := a.typeView()
	if a.manifest.lastTS.matches(&view, filepath.ToSlash(filePath(main.URI)), int(position.Character), text, false) {
		t.Fatal("stale config hit before watcher")
	}
	a.watchedFile(fileURI(config), false)
	validate(a, false)
	a.watchedFile(fileURI(config), true)
	if a.manifest.lastTS != nil || a.manifest.tsEditor != nil {
		t.Fatal("removed config retained cached paths")
	}
	a.watchedFile(fileURI(config), false)
	validate(a, false)
}

func TestTypeScriptExtendedConfigSnapshot(t *testing.T) {
	const strict = `{"compilerOptions":{"strictNullChecks":true}}`
	const loose = `{"compilerOptions":{"strictNullChecks":false}}`
	s, _ := createSnapshot(t, map[string]string{
		"main.ts":                   "const n: number = null;",
		"tsconfig.json":             `{"extends":["./cfg/tsconfig.shared.json","./cfg/tsconfig.web.dev.json"]}`,
		"cfg/tsconfig.shared.json":  loose,
		"cfg/tsconfig.web.dev.json": strict,
	})
	check := func(errorExpected bool) {
		t.Helper()
		result := snapshotRequest(t, s, "textDocument/diagnostic", snapshotQuery(s.uri("main.ts"), 0, 0), 0).(obj)
		items := result["items"].([]protocol.Diagnostic)
		if errorExpected && (len(items) != 1 || items[0].Code != "TS2322") || !errorExpected && len(items) != 0 {
			t.Fatalf("expected error %t, got %v", errorExpected, result)
		}
	}
	check(true)
	uri := s.uri("cfg/tsconfig.web.dev.json")
	snapshotRequest(t, s, "textDocument/didOpen", obj{"textDocument": obj{"uri": uri, "version": 1, "text": loose}}, 0)
	check(false)
	snapshotRequest(t, s, "textDocument/didChange", obj{"textDocument": obj{"uri": uri, "version": 2}, "contentChanges": []obj{{"text": strict}}}, 0)
	check(true)
	snapshotRequest(t, s, "textDocument/didChange", obj{"textDocument": obj{"uri": uri, "version": 3}, "contentChanges": []obj{{"text": loose}}}, 0)
	snapshotRequest(t, s, "textDocument/didClose", snapshotQuery(uri, 0, 0), 0)
	check(true)
	snapshotRequest(t, s, "textDocument/diagnostic", snapshotQuery(uri, 0, 0), -32004)
	snapshotRequest(t, s, "textDocument/didOpen", snapshotQuery(s.uri("cfg/private.json"), 0, 0), -32004)
}

func TestTypeScriptConfigScope(t *testing.T) {
	root := t.TempDir()
	sub := filepath.Join(root, "nested")
	if err := os.Mkdir(sub, 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"tsconfig.base.json", "private.json", "nested/tsconfig.other.json"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(`{"compilerOptions":{"noCheck":true}}`), 0600); err != nil {
			t.Fatal(err)
		}
	}
	s := tsSession(t, root)
	// A variant is only used by explicit inheritance, not as a fallback entry.
	doc := document{URI: fileURI(filepath.Join(root, "main.ts")), Version: 1, Text: "const n:number = 'bad';"}
	s.changeDocument("textDocument/didOpen", params{Document: doc})
	if _, items, ok := s.sourceDiagnostics(doc.URI); !ok || len(items) != 1 || items[0].Code != "TS2322" {
		t.Fatalf("variant selected automatically: %v", items)
	}
	s.roots = append(s.roots, sub)
	config := document{URI: fileURI(filepath.Join(root, "tsconfig.json")), Version: 1, Text: `{"extends":["./private.json","./nested/tsconfig.other.json"]}`}
	s.changeDocument("textDocument/didOpen", params{Document: config})
	check, items, ok := s.sourceDiagnostics(doc.URI)
	if !ok || check.Reason != "typescriptConfigPartial" || len(items) != 1 || items[0].Code != "TS2322" {
		t.Fatalf("configuration outside scope: %v %+v", items, check)
	}
	for _, name := range []string{"package.json", "tsconfig..json", "tsconfig.base.json.bak", "tsconfig.a..b.json", "tsconfig.a:b.json"} {
		if tsConfig(name) {
			t.Errorf("unexpected config %q", name)
		}
	}
}
