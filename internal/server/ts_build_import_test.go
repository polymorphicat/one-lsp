package server

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	"github.com/polymorphicat/one-lsp/internal/syntax"
)

func TestOpenScriptBuildImport(t *testing.T) {
	for _, tc := range []struct{ lang, ext, source, use string }{
		{"javascript", ".js", "exports.scale = n => 2*n;", "const lib = require('../lib/tool'); lib.scale(4)"},
		{"typescript", ".ts", "export function scale(n:number) {return n*2}", "import {scale} from '../lib/tool.js'; scale(4)"},
	} {
		t.Run(tc.lang, func(t *testing.T) {
			root := t.TempDir()
			for _, d := range []string{"tools/build/app", "tools/build/lib"} {
				if err := os.MkdirAll(filepath.Join(root, d), 0700); err != nil {
					t.Fatal(err)
				}
			}
			write := tsGraphWriter(t, root)
			target := write("tools/build/lib/tool"+tc.ext, tc.source)
			write("tools/build/lib/unrelated"+tc.ext, tc.source)
			caller := document{URI: write("tools/build/app/main"+tc.ext, ""), Version: 1, Text: tc.use}
			s := tsSession(t, root, tc.lang)
			s.ctx = t.Context()
			at := syntax.Positions([]byte(tc.use))(strings.LastIndex(tc.use, "scale"))
			p := params{Document: caller, Position: at}
			check := checkTSGraphDefinition(t, s, p)
			check("")
			s.changeDocument("textDocument/didOpen", p)
			check(target)
			for _, include := range []bool{false, true} {
				p.Context.IncludeDeclaration = include
				reply, failure := s.query(request{Method: "textDocument/references"}, p)
				if failure != nil {
					t.Fatal(failure)
				}
				var use, decl bool
				for _, r := range reply.([]protocol.Location) {
					if r.URI == caller.URI && r.Range.Start == at {
						use = true
					} else if r.URI == target {
						decl = true
					} else if r.URI != caller.URI {
						t.Fatalf("unexpected caller %v", r)
					}
				}
				if !use || decl != include {
					t.Fatalf("include=%v got %v", include, reply)
				}
			}
			if _, disk := s.seen[target]; disk || s.syntax.FileCount() != 1 || len(s.manifest.files) != 1 || s.manifest.known(filePath(target)) {
				t.Fatal("a transient import escaped into the workspace")
			}
			other := params{Document: document{URI: target, Version: 1, Text: ""}}
			s.changeDocument("textDocument/didOpen", other)
			check("")
			other.Document.Version = 2
			other.Changes = []struct {
				Text string `json:"text"`
			}{{"\n" + tc.source}}
			s.changeDocument("textDocument/didChange", other)
			got, failure := s.query(request{Method: "textDocument/definition"}, p)
			if failure != nil || len(got.([]protocol.Location)) != 1 || got.([]protocol.Location)[0].Range.Start.Line != 1 {
				t.Fatalf("expected overlay, got %v %v", got, failure)
			}
			other.Document.Version = 3
			other.Changes[0].Text = ""
			s.changeDocument("textDocument/didChange", other)
			check("")
			s.changeDocument("textDocument/didClose", other)
			check(target)
			write("tools/build/lib/tool"+tc.ext, "")
			check("")
			write("tools/build/lib/tool"+tc.ext, tc.source)
			check(target)
			p.Document.Version = 2
			p.Changes = []struct {
				Text string `json:"text"`
			}{{strings.ReplaceAll(tc.use, "tool", "missing")}}
			p.Position = syntax.Positions([]byte(p.Changes[0].Text))(strings.LastIndex(p.Changes[0].Text, "scale"))
			s.changeDocument("textDocument/didChange", p)
			checkTSGraphDefinition(t, s, p)("")
			s.changeDocument("textDocument/didClose", p)
			check("")
			if len(s.manifest.files) != 0 || s.syntax.FileCount() != 0 {
				t.Fatal("closed build files retained")
			}
		})
	}
}

func TestOpenScriptBuildImportBoundaries(t *testing.T) {
	root := t.TempDir()
	write := tsGraphWriter(t, root)
	for _, dir := range []string{"build", "build/.git", "build/node_modules", "build/out", "build/target", "build/.private", "build/lib", "build/nested", "build/build", "other/build", "out", "node_modules/build"} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0700); err != nil {
			t.Fatal(err)
		}
		write(dir+"/tool.js", "exports.scale=1;")
	}
	write("build/typed.ts", "export const scale=2;")
	write("build/barrel.js", "module.exports = require('./tool')")
	if err := os.Symlink(filepath.Join(root, "build/tool.js"), filepath.Join(root, "build/link.js")); err != nil {
		t.Skip("symlinks unavailable:", err)
	}
	if err := os.Symlink(filepath.Join(root, "build/lib"), filepath.Join(root, "build/alias")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), filepath.Join(root, "build/external")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "build/external/tool.js"), []byte("exports.scale=1;"), 0600); err != nil {
		t.Fatal(err)
	}
	s := tsSession(t, root, "javascript")
	s.ctx = t.Context()
	s.scan(fileURI(filepath.Join(root, "build/nested")))
	for _, tc := range []struct{ caller, module string }{
		{"build", "./.git/tool"}, {"build", "./node_modules/tool"}, {"build", "./out/tool"}, {"build", "./target/tool"},
		{"build", "./.private/tool"}, {"build", "./build/tool"}, {"build", "../other/build/tool"}, {"build", "../build/tool"},
		{"build", "./link"}, {"build", "./alias/tool"}, {"build", "./external/tool"}, {"build", "./alias/../tool"},
		{"build", "./nested/tool"}, {"build", "./typed"}, {"build", "./barrel"}, {"out", "./tool"}, {"node_modules/build", "./tool"},
		{"build/alias", "../tool"}, {"build", "./lib/../tool"}, {"build", "./node_modules/../tool"},
	} {
		t.Run(tc.caller+" "+tc.module, func(t *testing.T) {
			text := "const api=require('" + tc.module + "'); api.scale()"
			doc := document{URI: fileURI(filepath.Join(root, tc.caller, "main.js")), Version: 1, Text: text}
			p := params{Document: doc, Position: syntax.Positions([]byte(text))(strings.Index(text, "scale"))}
			s.changeDocument("textDocument/didOpen", p)
			defer s.changeDocument("textDocument/didClose", p)
			checkTSGraphDefinition(t, s, p)("")
		})
	}
}

func TestScriptBuildImportRequiresExactBinding(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "build"), 0700); err != nil {
		t.Fatal(err)
	}
	write := tsGraphWriter(t, root)
	write("build/tool.js", "exports.scale=1;")
	s := tsSession(t, root, "javascript")
	for _, text := range []string{
		"function f(require){const api=require('./tool'); api.scale()}",
		"require = override; require('./tool').scale()",
		"// require('./tool')\nother.scale()",
		"const m='./tool'; require(m).scale()",
		"const api=require('./tool'); delete api.scale; api.scale()",
		"const api=require('./tool'); const x=; api.scale()",
	} {
		p := params{Document: document{URI: fileURI(filepath.Join(root, "build/main.js")), Version: 1, Text: text}, Position: syntax.Positions([]byte(text))(strings.LastIndex(text, "scale"))}
		s.changeDocument("textDocument/didOpen", p)
		checkTSGraphDefinition(t, s, p)("")
		s.changeDocument("textDocument/didClose", p)
	}
	snap, _ := createSnapshot(t, map[string]string{"build/tool.js": "exports.scale=1;", "use.js": "const api=require('./build/tool'); api.scale()"})
	snapshotRequest(t, snap, "textDocument/didOpen", obj{"textDocument": obj{"uri": snap.uri("build/main.js"), "version": 1, "text": "require('./tool').scale()"}}, -32602)
	q := snapshotQuery(snap.uri("use.js"), 0, 39)
	if got := snapshotRequest(t, snap, "textDocument/definition", q, 0).([]protocol.Location); len(got) != 0 {
		t.Fatal("snapshot bypassed its manifest", got)
	}
}
