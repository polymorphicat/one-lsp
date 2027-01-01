package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	"github.com/polymorphicat/one-lsp/internal/rust"
)

func TestLanguageDeclarationRoutes(t *testing.T) {
	for _, tc := range []struct{ lang, file, src string }{
		{"go", "colors.go", "package colors\nfunc color(brush int) int { return brush }"},
		{"java", "Colors.java", "class Colors {\n int color(int brush) { return brush; }\n}"},
		{"kotlin", "Colors.kt", "package colors\nfun color(brush: Int): Int { return brush }"},
		{"csharp", "Colors.cs", "class Colors {\n int Color(int brush) { return brush; }\n}"},
		{"scala", "Colors.scala", "object Colors {\n def color(brush: Int): Int = brush\n}"},
		{"groovy", "Colors.groovy", "class Colors {\n int color(int brush) { return brush }\n}"},
		{"php", "colors.php", "<?php\nfunction color(int $brush) { return $brush; }"},
		{"zig", "colors.zig", "// color\nfn color(brush: i32) i32 { return brush; }"},
		{"dart", "colors.dart", "// color\nint color(int brush) { return brush; }"},
		{"lua", "colors.lua", "-- color\nlocal function color(brush) return brush end"},
		{"shellscript", "colors.sh", "#!/bin/bash\nbrush=1; echo \"$brush\""},
	} {
		t.Run(tc.lang, func(t *testing.T) {
			root := t.TempDir()
			path := filepath.Join(root, tc.file)
			if err := os.WriteFile(path, []byte(tc.src), 0600); err != nil {
				t.Fatal(err)
			}
			s := tsSession(t, root, tc.lang)
			if !s.providesDeclaration() {
				t.Fatal("missing capability")
			}
			var p params
			p.Document.URI = fileURI(path)
			line := strings.Split(tc.src, "\n")[1]
			target := "brush"
			if tc.lang == "php" {
				target = "$brush"
			}
			p.Position = protocol.Position{Line: 1, Character: uint32(strings.LastIndex(line, target))}
			result, failure := s.query(request{Method: "textDocument/declaration"}, p)
			got, ok := result.([]protocol.Location)
			want := protocol.Position{Line: 1, Character: uint32(strings.Index(line, target))}
			if failure != nil || !ok || len(got) != 1 || got[0].URI != p.Document.URI || got[0].Range.Start != want {
				t.Fatalf("got %v %v, want %v", result, failure, want)
			}
			p.Document.URI = fileURI(filepath.Join(t.TempDir(), tc.file))
			if result, failure := s.query(request{Method: "textDocument/declaration"}, p); result != nil || failure != nil {
				t.Fatalf("escaped root: %v %v", result, failure)
			}
		})
	}
	if s := tsSession(t, t.TempDir(), "cmake"); s.providesDeclaration() {
		t.Error("declaration advertised outside its language set")
	}
}

func TestRustDeclarationSelectsTraitNotBody(t *testing.T) {
	if !rust.Available {
		t.Skip("embedded analyzer required")
	}
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "src"), 0700); err != nil {
		t.Fatal(err)
	}
	source := `pub trait Brush { fn paint(&self); }
pub struct Red;
impl Brush for Red { fn paint(&self) {} }
pub fn run(brush: Red) { brush.paint(); }
`
	for file, value := range map[string]string{
		"Cargo.toml": "[package]\nname=\"palette\"\nversion=\"0.1.0\"\nedition=\"2021\"\n",
		"src/lib.rs": source,
	} {
		if err := os.WriteFile(filepath.Join(root, file), []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	s := tsSession(t, root, "rust")
	var p params
	p.Document.URI = fileURI(filepath.Join(root, "src", "lib.rs"))
	p.Position = protocol.Position{Line: 3, Character: uint32(strings.Index(strings.Split(source, "\n")[3], "paint"))}
	for _, item := range []struct {
		method string
		line   uint32
	}{{"declaration", 0}, {"definition", 2}} {
		result, failure := s.query(request{Method: "textDocument/" + item.method}, p)
		data, err := json.Marshal(result)
		var sites []protocol.Location
		if failure != nil || err != nil || json.Unmarshal(data, &sites) != nil || len(sites) != 1 || sites[0].URI != p.Document.URI || sites[0].Range.Start.Line != item.line {
			t.Fatalf("%s: got %s error %v, want line %d", item.method, data, failure, item.line)
		}
	}
}
