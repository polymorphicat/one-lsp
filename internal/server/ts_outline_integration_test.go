package server

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func TestTypeScriptDocumentSymbolCapabilities(t *testing.T) {
	const source = `export class Store {
  constructor(/*中🌿 */ public readonly staticValue: string, plain: string) {}
  static staticValue(text: string) { return new Store(text, ""); }
  set(value: number) {}
  ignoreTarget(value: number) {}
  scan(rows: [number, number][], targets: number[], existing: number) {
    for (const [loopOnlyKey, /* 🍃 */ set] of rows) { this.set(loopOnlyKey + set); }
    for (const ignoreTarget of targets) { this.ignoreTarget(ignoreTarget); }
    for (existing of targets) { this.set(existing); }
  }
  readonly enabled = true;
  static {
    new class Nested { constructor(public enabled = false, readonly nestedOnly = 1) {} }();
  }
}`
	lines := strings.Split(source, "\n")
	for _, tc := range []struct {
		name         string
		hierarchical bool
	}{{"flat", false}, {"hierarchical", true}} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			uri := tsGraphWriter(t, root)("store.ts", "// saved version\n")
			s := &session{workspace: *memoryWorkspace(&Pool{})}
			t.Cleanup(s.close)
			call := func(method string, p obj) any {
				t.Helper()
				raw, err := json.Marshal(p)
				if err != nil {
					t.Fatal(err)
				}
				result, failure := s.dispatch(request{Method: method, Params: raw})
				if failure != nil {
					t.Fatal(method, failure)
				}
				return result
			}
			call("initialize", obj{
				"rootUri": fileURI(root),
				"capabilities": obj{"textDocument": obj{"documentSymbol": obj{
					"hierarchicalDocumentSymbolSupport": tc.hierarchical,
				}}},
				"initializationOptions": obj{"languages": []string{"typescript"}, "indexMode": onDemand, "disableIndexCache": true},
			})
			call("initialized", nil)
			call("textDocument/didOpen", obj{"textDocument": obj{
				"uri": uri, "languageId": "typescript", "version": 1, "text": source,
			}})
			doc := obj{"textDocument": obj{"uri": uri}}
			result := call("textDocument/documentSymbol", doc)

			// Pin UTF-16 token starts independently of the parser. A method
			// and a property can have the same name in the same class.
			type symbol struct {
				path string
				kind int
				body string
			}
			// Flat symbols carry only their immediate container and retain
			// the index's Field kind for ordinary class fields.
			loopParent, nestedParent, fieldKind := "scan/", "Nested/", 8
			if tc.hierarchical {
				loopParent, nestedParent, fieldKind = "Store/scan/", "Store/Nested/", 7
			}
			want := map[protocol.Position]symbol{
				{Line: 0, Character: 13}:  {"Store", 5, source},
				{Line: 1, Character: 2}:   {"Store/constructor", 9, strings.TrimSpace(lines[1])},
				{Line: 1, Character: 39}:  {"Store/staticValue", 7, "public readonly staticValue: string"},
				{Line: 2, Character: 9}:   {"Store/staticValue", 6, strings.TrimSpace(lines[2])},
				{Line: 3, Character: 2}:   {"Store/set", 6, strings.TrimSpace(lines[3])},
				{Line: 4, Character: 2}:   {"Store/ignoreTarget", 6, strings.TrimSpace(lines[4])},
				{Line: 5, Character: 2}:   {"Store/scan", 6, strings.TrimSpace(strings.Join(lines[5:10], "\n"))},
				{Line: 6, Character: 16}:  {loopParent + "loopOnlyKey", 14, "loopOnlyKey"},
				{Line: 6, Character: 38}:  {loopParent + "set", 14, "set"},
				{Line: 7, Character: 15}:  {loopParent + "ignoreTarget", 14, "ignoreTarget"},
				{Line: 10, Character: 11}: {"Store/enabled", fieldKind, "readonly enabled = true"},
				{Line: 12, Character: 14}: {"Store/Nested", 5, "class Nested { constructor(public enabled = false, readonly nestedOnly = 1) {} }"},
				{Line: 12, Character: 23}: {nestedParent + "constructor", 9, "constructor(public enabled = false, readonly nestedOnly = 1) {}"},
				{Line: 12, Character: 42}: {nestedParent + "enabled", 7, "public enabled = false"},
				{Line: 12, Character: 68}: {nestedParent + "nestedOnly", 7, "readonly nestedOnly = 1"},
			}
			check := func(parent, name string, kind int, token, body protocol.Range) string {
				t.Helper()
				path := strings.TrimPrefix(parent+"/"+name, "/")
				expected, ok := want[token.Start]
				if !ok || path != expected.path || kind != expected.kind || outlineText(t, source, token) != name {
					t.Fatalf("unexpected or duplicate %s (kind %d) at %+v, expected %+v", path, kind, token, expected)
				}
				if tc.hierarchical && outlineText(t, source, body) != expected.body {
					t.Fatalf("%s spans %q, want %q", path, outlineText(t, source, body), expected.body)
				}
				delete(want, token.Start)
				return path
			}
			if tc.hierarchical {
				var walk func(string, []*protocol.DocumentSymbol)
				walk = func(parent string, nodes []*protocol.DocumentSymbol) {
					for _, node := range nodes {
						path := check(parent, node.Name, node.Kind, node.Selection, node.Range)
						walk(path, node.Children)
					}
				}
				walk("", result.([]*protocol.DocumentSymbol))
			} else {
				for _, item := range result.([]protocol.SymbolInfo) {
					if item.Location.URI != uri {
						t.Fatal("wrong document", item)
					}
					check(item.Container, item.Name, item.Kind, item.Location.Range, protocol.Range{})
				}
			}
			if len(want) != 0 {
				t.Fatalf("missing declarations %+v", want)
			}
			for _, query := range []string{"loopOnlyKey", "Nested"} {
				if local := call("workspace/symbol", obj{"query": query}).([]protocol.SymbolInfo); len(local) != 0 {
					t.Fatalf("local %s leaked into workspace search: %+v", query, local)
				}
			}
			fields := call("workspace/symbol", obj{"query": "enabled"}).([]protocol.SymbolInfo)
			if len(fields) != 1 || fields[0].Kind != 8 || fields[0].Container != "Store" || fields[0].Location.URI != uri ||
				outlineText(t, source, fields[0].Location.Range) != "enabled" {
				t.Fatalf("wrong workspace field %+v", fields)
			}
			call("textDocument/didClose", doc)
			if raw, err := json.Marshal(call("textDocument/documentSymbol", doc)); err != nil || string(raw) != "[]" {
				t.Fatalf("expected empty saved outline after close, got %s (%v)", raw, err)
			}
		})
	}
}
