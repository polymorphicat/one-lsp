package server

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func outlineSession(t *testing.T, path string, enabled bool) (*session, string) {
	t.Helper()
	root := t.TempDir()
	s := &session{workspace: *memoryWorkspace(&Pool{})}
	t.Cleanup(s.close)
	var init params
	init.RootURI = fileURI(root)
	init.Options.Languages = []string{sourceLanguage(path)}
	init.Options.IndexMode = onDemand
	init.Options.DisableCache = true
	init.Capabilities.TextDocument.DocumentSymbol.Hierarchical = enabled
	if _, err := s.initialize(init); err != nil {
		t.Fatal(err)
	}
	return s, fileURI(filepath.Join(root, path))
}

func outlineQuery(t *testing.T, s *session, uri string) any {
	t.Helper()
	result, err := s.query(request{Method: "textDocument/documentSymbol"}, params{Document: document{URI: uri}})
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func outlineText(t *testing.T, text string, r protocol.Range) string {
	t.Helper()
	start, ok := protocol.Offset(text, r.Start)
	end, ok2 := protocol.Offset(text, r.End)
	if !ok || !ok2 || end < start {
		t.Fatalf("invalid span %+v in %q", r, text)
	}
	return text[start:end]
}

func TestHierarchicalDocumentSymbols(t *testing.T) {
	for _, tc := range []struct{ path, prefix, body, suffix, ancestors string }{
		{"f.go", "package p\n", "func Scale(x int) int { return 2*x }", "\n", ""},
		{"Type.go", "package p\n", "type Scale struct{ Size int }", "\n", ""},
		{"field.go", "package p\ntype Box struct { ", "Scale int", "; Width string }", "Box"},
		{"group.go", "package p\nconst (\nOther=1\n", "Scale = 2", "\n)\n", ""},
		{"Box.java", "class Box { ", "public int Scale(int n) { return n*2; }", " }", "Box"},
		{"Box.kt", "class Box {\n    ", "fun Scale(n: Int) = n*2", "\n}", "Box"},
		{"Box.scala", "class Box {\n  ", "def Scale(n: Int): Int = n * 2", "\n}", "Box"},
		{"Box.groovy", "class Box {\n  ", "int Scale(int n) { n * 2 }", "\n}", "Box"},
		{"f.ts", "/* 🌳 */ ", "export function Scale(n: number) { return n * 2; }", "\r\n", ""},
		{"overload.ts", "", "export function Scale(n: number): number;", "\nexport function Scale(n: any) { return n * 2; }\n", ""},
		{"prop.ts", "export const api = { ", "Scale: (n: number) => n * 2", " };\n", "api"},
		{"f.js", "export class Box { ", "Scale(n) { return 2*n; }", " }", "Box"},
		{"f.py", "class Box:\n    ", "@staticmethod\n    def Scale(n):\n        return n * 2", "\n", "Box"},
		{"f.rs", "pub mod calc {\n  ", "pub fn Scale(n: u64) -> u64 { n * 2 }", "\n}", "calc"},
		{"f.c", "", "static int Scale(int n) { return n * 2; }", "\n", ""},
		{"f.cpp", "struct Box { ", "int Scale(int n) { return n * 2; }", " };", "Box"},
		{"f.cs", "namespace Lab { public class Box { ", "public static int Scale(int n) { return n * 2; }", " } }", "Lab/Box"},
		{"f.php", "<?php\nclass Box {\n  ", "public static function Scale(int $n): int { return $n * 2; }", "\n}", "Box"},
		{"f.sh", "", "Scale() { echo $((2*$1)); }", "\n", ""},
		{"f.zig", "", "pub fn Scale(n: i32) i32 { return n * 2; }", "\n", ""},
		{"f.lua", "local box = {}\n", "function box.Scale(n) return n * 2 end", "\nreturn box\n", ""},
		{"alias.zig", "const M = @import(\"lib.zig\");\n", "pub const Scale = M.scale;", "\n", ""},
		{"alias.lua", "local api = {}\n", "api.Scale = other.scale", "\nreturn api\n", ""},
		{"local.lua", "", "local Scale = 12", "\n", ""},
		{"box.dart", "class Box { ", "Box.Scale(this.n);", " final int n; }", "Box"},
		{"factory.dart", "class Box { ", "factory Box.Scale(int n) => Box(n);", " Box(this.n); final int n; }", "Box"},
		{"unnamed.dart", "class Scale { ", "Scale(int n) { print(n); }", " }", "Scale"},
		{"field.dart", "class Box { ", "int get Scale => 2;", " }", "Box"},
		{"prototype.h", "", "int Scale(int n);", "\n", ""},
		{"templ.cpp", "", "template<class T> T Scale(T n) { return n+n; }", "\n", ""},
		{"field.cs", "class Box { ", "public readonly int Scale = 42;", " }", "Box"},
		{"several.ts", "export const x=3, ", "Scale = 4", ", y = 5;", ""},
		{"id.ts", "", "export const /*note*/ Scale = 5;", "\n", ""},
		{"decl.ts", "", "declare function Scale(n: number): number;", "\n", ""},
		{"macro.rs", "pub mod x { guard! { /*🙂*/ ", "fn Scale() { call(); }", " } }", "x"},
		{"conditional.rs", "guard! { #![any(feature = \"testing\")] impl Box { ", "fn Scale() { run() }", " } }", ""},
		{"impl.rs", "guard! { impl<> Box { ", "unsafe fn Scale(&self) { x(); }", " } }", ""},
		{"derived.rs", "", "#[derive(Scale)]", "\nstruct Kit;", ""},
		{"f.dart", "", "int Scale(int n) => n * 2;", "\n", ""},
	} {
		t.Run(tc.path, func(t *testing.T) {
			s, uri := outlineSession(t, tc.path, true)
			text := tc.prefix + tc.body + tc.suffix
			s.changeDocument("textDocument/didOpen", params{Document: document{URI: uri, Text: text, Version: 1}})
			value := outlineQuery(t, s, uri)
			nodes, ok := value.([]*protocol.DocumentSymbol)
			if !ok {
				t.Fatalf("unexpected result %T", value)
			}
			names := strings.Split(strings.TrimPrefix(tc.ancestors+"/Scale", "/"), "/")
			for i, name := range names {
				var hit *protocol.DocumentSymbol
				for _, d := range nodes {
					if d.Name == name && (i < len(names)-1 || outlineText(t, text, d.Range) == tc.body) {
						if hit != nil {
							t.Fatalf("duplicated %q", name)
						}
						hit = d
					}
				}
				if hit == nil {
					raw, _ := json.Marshal(value)
					t.Fatalf("missing %q or incorrect range for %q in %s", name, tc.body, raw)
				}
				if got := outlineText(t, text, hit.Selection); got != name {
					t.Fatalf("selection=%q, want %q", got, name)
				}
				nodes = hit.Children
			}
		})
	}
}

func TestOutlineFollowsUnsavedTextAndRemoval(t *testing.T) {
	s, uri := outlineSession(t, "change.ts", true)
	s.changeDocument("textDocument/didOpen", params{Document: document{URI: uri, Text: "class Old { Scale() {} }", Version: 1}})
	for v, name := range []string{"Old", "New", "", "Restored"} {
		if v > 0 {
			text := "// class Old { Scale() {} }\r\n"
			if name != "" {
				text += "class " + name + " { Scale() {} }\r\n"
			}
			p := params{Document: document{URI: uri, Version: v + 1}}
			p.Changes = []struct {
				Text string `json:"text"`
			}{{Text: text}}
			s.changeDocument("textDocument/didChange", p)
		}
		nodes := outlineQuery(t, s, uri).([]*protocol.DocumentSymbol)
		if name == "" {
			if nodes == nil || len(nodes) != 0 {
				t.Fatalf("stale symbols %+v", nodes)
			}
		} else if len(nodes) != 1 || nodes[0].Name != name || len(nodes[0].Children) != 1 || nodes[0].Children[0].Name != "Scale" {
			t.Fatalf("version %d: %+v", v+1, nodes)
		}
	}
}

func TestFlatSymbolsStayCompatible(t *testing.T) {
	s, uri := outlineSession(t, "f.go", false)
	text := "package api\nfunc Scale() {}"
	s.changeDocument("textDocument/didOpen", params{Document: document{URI: uri, Text: text, Version: 1}})
	for _, mode := range []bool{false, true} {
		s.hierarchicalSymbols = mode
		value, err := s.query(request{Method: "workspace/symbol"}, params{Query: "Scale"})
		if err != nil {
			t.Fatal(err)
		}
		uses := []any{value}
		if !mode {
			uses = append(uses, outlineQuery(t, s, uri))
		}
		for _, result := range uses {
			flat, ok := result.([]protocol.SymbolInfo)
			if !ok || len(flat) != 1 || flat[0].Name != "Scale" || flat[0].Location.URI != uri || outlineText(t, text, flat[0].Location.Range) != "Scale" {
				t.Fatalf("unexpected symbols %#v", result)
			}
		}
	}
}

func TestOutlineIgnoresNonDeclarations(t *testing.T) {
	for _, tc := range []struct{ path, text string }{
		{"hidden.rs", `macro_rules! build { () => { fn Scale() {} }; }
fn outer() { let _ = stringify!{ fn Scale() {} }; }
fn ok() { let _ = "fn Scale() {}"; }
`},
		{"hidden.lua", "local value = api.Scale\nlocal other = 'function Scale() end'\na,b=api.Scale,0\n"},
		{"hidden.zig", "const x = api.Scale;\n// pub const Scale = x;\n"},
		{"hidden.dart", "class Box { Box(int Scale); }\n"},
		{"hidden.ts", "const obj = { value: a.Scale }; // function Scale() {}\n"},
		{"hidden.hpp", "int other(int Scale);\nvoid use(){ Scale(); }\n"},
	} {
		t.Run(tc.path, func(t *testing.T) {
			s, uri := outlineSession(t, tc.path, true)
			s.changeDocument("textDocument/didOpen", params{Document: document{URI: uri, Text: tc.text, Version: 1}})
			queue := outlineQuery(t, s, uri).([]*protocol.DocumentSymbol)
			for len(queue) > 0 {
				node := queue[0]
				if node.Name == "Scale" {
					t.Fatalf("reference or literal reported as symbol: %+v", node)
				}
				queue = append(queue[1:], node.Children...)
			}
		})
	}
}

func TestOutlineDerivesShareSourceButSelectTheirOwnTokens(t *testing.T) {
	s, uri := outlineSession(t, "access.rs", true)
	attr := "#[derive(Clone, Default)]"
	text := attr + "\nstruct Packet;\n"
	s.changeDocument("textDocument/didOpen", params{Document: document{URI: uri, Text: text, Version: 1}})
	roots := outlineQuery(t, s, uri).([]*protocol.DocumentSymbol)
	if len(roots) != 3 {
		t.Fatalf("got %d entries", len(roots))
	}
	for i, name := range []string{"Clone", "Default"} {
		node := roots[i]
		if node.Name != name || node.Kind != 20 || node.Detail != "derive attribute" || len(node.Children) != 0 ||
			outlineText(t, text, node.Range) != attr || outlineText(t, text, node.Selection) != name {
			t.Fatalf("incorrect attribute entry %+v", node)
		}
	}
	if roots[2].Name != "Packet" || outlineText(t, text, roots[2].Range) != "struct Packet;" {
		t.Fatal(roots[2])
	}
}
