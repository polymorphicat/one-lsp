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
