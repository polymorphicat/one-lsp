package server

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	"github.com/polymorphicat/one-lsp/internal/syntax"
)

func TestBuildFileDeclarationRoutes(t *testing.T) {
	const cmake = "include(api)\n@draw()"
	const conditional = "include(api)\nif(SWAP)\n  include(other)\nendif()\n@draw()"
	const otherCMake = "function(draw)\nendfunction()\nfunction(wipe)\nendfunction()"
	const pom = "<project><properties><draw>1</draw></properties>\n<version>${@draw}</version></project>"
	const task = "tasks.register(\"draw\")\ntasks.named(\"@draw\")"
	const otherTask = "tasks.register(\"draw\")\ntasks.register(\"wipe\")"
	const duplicate = "tasks.create(\"draw\")\n" + task
	for _, tc := range []struct {
		lang, file, source, ambiguous string
		other, noise                  string
	}{
		{"c", "CMakeLists.txt", cmake, conditional, "other.cmake", otherCMake},
		{"cpp", "CMakeLists.txt", cmake, conditional, "other.cmake", otherCMake},
		{"java", "pom.xml", pom, strings.Replace(pom, "<draw>", "<draw>2</draw><draw>", 1),
			"other/pom.xml", "<project><properties><draw>4</draw><wipe>8</wipe></properties></project>"},
		{"groovy", "build.gradle", task, duplicate, "other/build.gradle", otherTask},
		{"kotlin", "build.gradle.kts", task, duplicate, "other/build.gradle.kts", otherTask},
	} {
		for _, mode := range []string{onDemand, "preload"} {
			t.Run(tc.lang+"/"+mode, func(t *testing.T) {
				root := t.TempDir()
				write := func(file, text string) string {
					t.Helper()
					path := filepath.Join(root, file)
					if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(path, []byte(text), 0600); err != nil {
						t.Fatal(err)
					}
					return fileURI(path)
				}
				source := strings.Replace(tc.source, "@", "", 1)
				uri := write(tc.file, source)
				write(tc.other, tc.noise)
				target, decl := uri, source
				if tc.file == "CMakeLists.txt" {
					decl = "function(draw)\nendfunction()"
					target = write("api.cmake", decl)
				}
				s := &session{workspace: *memoryWorkspace(&Pool{})}
				t.Cleanup(s.close)
				var init params
				init.RootURI, init.Options.IndexMode = fileURI(root), mode
				init.Options.Languages, init.Options.DisableCache = []string{tc.lang}, true
				if _, failure := s.initialize(init); failure != nil || !s.providesDeclaration() {
					t.Fatal("missing declaration provider", failure)
				}
				offset := strings.Index(decl, "draw")
				pos := syntax.Positions([]byte(decl))
				want := protocol.Location{URI: target, Range: protocol.Range{Start: pos(offset), End: pos(offset + len("draw"))}}
				check := func(marked string, expected ...protocol.Location) {
					t.Helper()
					p := params{Document: document{URI: uri}, Position: syntax.Positions([]byte(marked))(strings.Index(marked, "@"))}
					for _, method := range []string{"declaration", "definition"} {
						answer, failure := s.query(request{Method: "textDocument/" + method}, p)
						hits, ok := answer.([]protocol.Location)
						if failure != nil || !ok && answer != nil || !slices.Equal(hits, expected) {
							t.Fatalf("%s at %v in %q: got %v, error %v, want %v", method, p.Position, marked, answer, failure, expected)
						}
					}
				}
				// Request declaration first, before opening any document.
				check(tc.source, want)
				edit := params{Document: document{URI: uri, Version: 1, Text: source}}
				s.changeDocument("textDocument/didOpen", edit)
				for _, text := range []string{strings.Replace(tc.source, "@draw", "@wipe", 1), tc.ambiguous} {
					edit.Document.Version++
					edit.Changes = []struct {
						Text string `json:"text"`
					}{{strings.Replace(text, "@", "", 1)}}
					s.changeDocument("textDocument/didChange", edit)
					check(text)
				}
				s.changeDocument("textDocument/didClose", edit)
				check(tc.source, want)
				// Open buffers outside this root cannot supply a declaration.
				edit.Document.URI = fileURI(filepath.Join(t.TempDir(), tc.file))
				s.changeDocument("textDocument/didOpen", edit)
				edit.Position = syntax.Positions([]byte(tc.source))(strings.Index(tc.source, "@"))
				if result, err := s.query(request{Method: "textDocument/declaration"}, edit); err != nil || result != nil {
					t.Fatalf("out-of-scope declaration %v, error %v", result, err)
				}
			})
		}
	}
}
