//go:build rust_analyzer

package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func TestRustCallDoesNotFallBackToModule(t *testing.T) {
	root := t.TempDir()
	t.Setenv("RUST_SRC_PATH", filepath.Join(root, "no-sdk"))
	const source = `mod collect;
pub use collect::collect;
pub fn invoke() { crate::collect(); }
pub fn helper() { crate::collect::helper(); }
`
	const target = "pub fn collect() {}\npub fn helper() {}\n"
	app, dependency := filepath.Join(root, "lib.rs"), filepath.Join(root, "collect.rs")
	for path, data := range map[string]string{
		app: source, dependency: target, filepath.Join(root, "Cargo.toml"): "[package]\nname='demo'\nedition='2021'\n[lib]\npath='lib.rs'",
	} {
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	s := tsSession(t, root, "rust")
	open := func(text string) {
		s.changeDocument("textDocument/didOpen", params{Document: document{URI: fileURI(dependency), Text: text, Version: 1}})
	}
	ask := func(line uint32, want int) {
		t.Helper()
		col := strings.Index(strings.Split(source, "\n")[line], "collect")
		pos := protocol.Position{Line: line, Character: uint32(col)}
		raw, state := s.rustQuery(fileURI(app), "textDocument/definition", params{Position: pos})
		var hits []protocol.Location
		if err := json.Unmarshal(raw, &hits); err != nil || len(hits) != want || want > 0 && hits[0].URI != fileURI(dependency) {
			t.Fatalf("line %d: expected %d, got %s (%+v)", line, want, raw, state)
		}
		if want > 0 && line == 2 && hits[0].Range.Start.Character != 7 {
			t.Fatalf("callee must select the function: %s", raw)
		}
	}
	ask(2, 1)
	open("")
	ask(2, 0)
	s.changeDocument("textDocument/didClose", params{Document: document{URI: fileURI(dependency)}})
	ask(2, 1)
	open("pub fn helper() {}\n")
	ask(2, 0)
	ask(3, 1)
}
