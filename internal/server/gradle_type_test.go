package server

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func TestGradleLocalTypeAsFirstRequest(t *testing.T) {
	root := t.TempDir()
	pkg := filepath.Join(root, "buildSrc", "src", "main", "kotlin", "art")
	if err := os.MkdirAll(pkg, 0700); err != nil {
		t.Fatal(err)
	}
	lib, script := filepath.Join(pkg, "Shapes.kt"), filepath.Join(root, "build.gradle.kts")
	code := "import art.Pen\nfun paint(brush: Pen) {\n    brush.draw()\n}\n"
	for file, body := range map[string]string{
		lib:    "package art\ninterface Pen { fun draw() }",
		script: code,
	} {
		if err := os.WriteFile(file, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		method, path string
		start        protocol.Position
	}{
		{"definition", script, protocol.Position{Line: 1, Character: 10}},
		{"typeDefinition", lib, protocol.Position{Line: 1, Character: 10}},
	} {
		t.Run(tc.method, func(t *testing.T) {
			s := tsSession(t, root, "kotlin")
			var p params
			p.Document.URI = fileURI(script)
			p.Position = protocol.Position{Line: 2, Character: 4}
			result, failure := s.query(request{Method: "textDocument/" + tc.method}, p)
			got, ok := result.([]protocol.Location)
			if failure != nil || !ok || len(got) != 1 || got[0].URI != fileURI(tc.path) || got[0].Range.Start != tc.start {
				t.Fatalf("first request got %+v error %v", result, failure)
			}
			if tc.method == "definition" && s.manifest.files[lib] != "" {
				t.Error("local definition eagerly loaded buildSrc")
			}
		})
	}
}
