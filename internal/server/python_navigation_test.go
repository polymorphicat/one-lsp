package server

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func TestPythonNavigationColdSubclassAndOverlay(t *testing.T) {
	root := t.TempDir()
	const original = "from parent import Mid as Inherited\nclass Red(Inherited):\n    def draw(self): pass\n"
	files := map[string]string{
		"palette.py": "class Brush:\n    def draw(self): pass\n",
		"parent.py":  "from palette import Brush\nclass Mid(Brush): pass\n",
		"red.py":     original,
		"blue.py":    "from palette import Brush\nclass Blue(Brush):\n    def draw(self): pass\n",
		"noise.py":   "class Brush:\n    def draw(self): pass\nclass Wrong(Brush):\n    def draw(self): pass\n",
		"caller.py":  "from palette import Brush\ndef f(p: Brush):\n    p.draw()\n",
	}
	for i := range 45 {
		files[fmt.Sprintf("unused%d.py", i)] = "print('unused')\n"
	}
	for name, text := range files {
		if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, method := range []string{"implementation", "typeDefinition", "definition"} {
		t.Run(method, func(t *testing.T) {
			s := tsSession(t, root, "python")
			uri := func(name string) string { return fileURI(filepath.Join(root, name)) }
			ask := func(m string, col uint32, names ...string) {
				t.Helper()
				var p params
				p.Document.URI = uri("caller.py")
				p.Position = protocol.Position{Line: 2, Character: col}
				result, failure := s.query(request{Method: "textDocument/" + m}, p)
				got, ok := result.([]protocol.Location)
				if failure != nil || !ok || len(got) != len(names) {
					t.Fatalf("%s got %v error=%v want %v", m, result, failure, names)
				}
				for _, name := range names {
					if !slices.ContainsFunc(got, func(site protocol.Location) bool { return site.URI == uri(name) }) {
						t.Fatalf("%s missing %s in %v", m, name, got)
					}
				}
			}
			switch method {
			case "typeDefinition":
				ask(method, 4, "palette.py")
			case "definition":
				ask(method, 6, "palette.py")
			case "implementation":
				ask(method, 6, "blue.py", "red.py")
			}
			if method != "implementation" && s.manifest.loaded > 2 {
				t.Fatalf("simple navigation loaded %d files", s.manifest.loaded)
			}
			ask("implementation", 6, "blue.py", "red.py")
			edit := params{Document: document{URI: uri("red.py"), Version: 3, Text: "from noise import Brush\nclass Red(Brush):\n    def draw(self): pass\n"}}
			s.changeDocument("textDocument/didOpen", edit)
			ask("implementation", 6, "blue.py")
			s.changeDocument("textDocument/didClose", edit)
			ask("implementation", 6, "blue.py", "red.py")
			ask("definition", 6, "palette.py")
			if s.manifest.loaded > len(files)-45 {
				t.Fatalf("indexed unrelated files: %d", s.manifest.loaded)
			}
		})
	}
}

func TestPythonLocalReferenceSelection(t *testing.T) {
	root := t.TempDir()
	const source = `def choose(flag):
    if flag:
        selected = 1
    else:
        selected = 2
    def captured():
        return selected
    def shadow(selected):
        return selected
    return selected
`
	files := map[string]string{"local.py": source, "use.py": "from local import selected\nprint(selected)\n"}
	for i := range 40 {
		files[fmt.Sprintf("other%d.py", i)] = "def noise(selected): return selected\n"
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	s := tsSession(t, root, "python")
	s.ctx = t.Context()
	local := fileURI(filepath.Join(root, "local.py"))
	refs := func(line, character uint32) []protocol.Location {
		t.Helper()
		var p params
		p.Document.URI = local
		p.Position = protocol.Position{Line: line, Character: character}
		p.Context.IncludeDeclaration = true
		raw, failure := s.query(request{Method: "textDocument/references"}, p)
		got, ok := raw.([]protocol.Location)
		if failure != nil || !ok {
			t.Fatalf("references %v %v", raw, failure)
		}
		return got
	}
	for _, at := range [][2]uint32{{6, 15}, {4, 8}, {9, 11}, {2, 8}} {
		sites := refs(at[0], at[1])
		var lines []uint32
		for _, site := range sites {
			if site.URI != local {
				t.Fatal(sites)
			}
			lines = append(lines, site.Range.Start.Line)
		}
		if !slices.Equal(lines, []uint32{2, 4, 6, 9}) || s.manifest.loaded != 1 {
			t.Fatalf("references %v loaded %d", sites, s.manifest.loaded)
		}
	}
	// The same spelling and position now denote a module export. A stale
	// local proof would hide the import and call in use.py.
	edit := params{Document: document{URI: local, Version: 1, Text: "\nif True:\n        selected = 1\n"}}
	s.changeDocument("textDocument/didOpen", edit)
	sites := refs(2, 8)
	user := fileURI(filepath.Join(root, "use.py"))
	if len(sites) != 3 || sites[1].URI != user || sites[2].URI != user {
		t.Fatalf("missing external callers %v", sites)
	}
	s.changeDocument("textDocument/didClose", edit)
	if sites := refs(6, 15); len(sites) != 4 {
		t.Fatal("lost closure after close", sites)
	}
}
