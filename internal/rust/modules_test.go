//go:build rust_analyzer

package rust

import (
	"encoding/json"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func virtualRust(t *testing.T, sources map[string]string, first string, pinned bool) (*Engine, func(string) string) {
	t.Helper()
	root := t.TempDir()
	full := func(name string) string { return filepath.Join(root, name) }
	var files []string
	for path := range sources {
		files = append(files, full(path))
	}
	engine := new(Engine)
	t.Cleanup(engine.Close)
	read := func(path string) ([]byte, error) {
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return nil, err
		}
		text, ok := sources[filepath.ToSlash(rel)]
		if !ok {
			return nil, fs.ErrNotExist
		}
		return []byte(text), nil
	}
	if err := engine.LoadWithOptions(root, full(first), files, read, "", Options{sourceOnly: pinned}); err != nil {
		t.Fatal(err)
	}
	return engine, full
}

func rustBinding(t *testing.T, e *Engine, path, method, source, symbol, want string) {
	t.Helper()
	start := strings.LastIndex(source, symbol)
	if start < 0 {
		t.Fatal("missing token", symbol)
	}
	lines := strings.Split(source[:start], "\n")
	at := protocol.Position{Line: uint32(len(lines) - 1), Character: uint32(len(lines[len(lines)-1]))}
	raw, state := e.Query(path, Request{Method: "textDocument/" + method, Position: at})
	var hits []protocol.Location
	if json.Unmarshal(raw, &hits) != nil {
		t.Fatalf("%s %s unavailable: %+v (%s)", method, path, state, raw)
	}
	if want == "" {
		if len(hits) > 0 {
			t.Fatalf("unexpected %s at %s for %s: %s", method, path, symbol, raw)
		}
		return
	}
	if len(hits) != 1 || hits[0].URI != protocol.FileURI(want) || hits[0].Range.Start != (protocol.Position{Character: 7}) {
		t.Fatalf("%s at %s for %s expected %s at 0:7, got %s", method, path, symbol, want, raw)
	}
}

func TestStandaloneRustEntrypoints(t *testing.T) {
	files := map[string]string{
		"src/lib.rs":        "mod api;\npub fn render() { api::ping(); }",
		"src/api/mod.rs":    "mod detail;\npub use detail::call as ping;",
		"src/api/detail.rs": "pub fn call() {}",
		"src/main.rs":       "mod blue;\nfn main() { blue::ping(); }",
		"src/blue.rs":       "pub fn ping() {}",
		"src/unused.rs":     "pub fn ping() {}",
	}
	roots := []string{"src/lib.rs", "src/main.rs"}
	targets := []string{"src/api/detail.rs", "src/blue.rs"}
	for _, pinned := range []bool{false, true} {
		for first, entry := range roots {
			e, full := virtualRust(t, files, entry, pinned)
			for _, index := range []int{first, 1 - first, first} {
				path := roots[index]
				for _, method := range []string{"declaration", "definition"} {
					rustBinding(t, e, full(path), method, files[path], "ping", full(targets[index]))
				}
			}
			e.Close()
		}
	}
}

func TestRustModulePathsRespectExplicitChoice(t *testing.T) {
	const call = "mod api;\npub fn show(){api::paint();}"
	files := map[string]string{
		"src/lib.rs":     call,
		"src/api.rs":     "pub fn paint(){}",
		"src/api/mod.rs": "pub fn paint(){}",
	}
	for _, pinned := range []bool{false, true} {
		e, full := virtualRust(t, files, "src/lib.rs", pinned)
		for _, tc := range []struct{ attr, chosen string }{
			{},
			{`#[path = "api/mod.rs"]`, "api/mod.rs"},
			{`#[path = "api.rs"]`, "api.rs"},
			{`#[cfg_attr(any(), path = "api.rs")]`, ""},
			{`#[cfg_attr(all(), path = "api/mod.rs")]`, "api/mod.rs"},
			{},
		} {
			source, want := tc.attr+"\n"+call, ""
			if tc.chosen != "" {
				want = full("src/" + tc.chosen)
			}
			e.Change(full("src/lib.rs"), source)
			for _, method := range []string{"definition", "declaration"} {
				rustBinding(t, e, full("src/lib.rs"), method, source, "paint", want)
			}
		}
		e.Close()
	}
}

func TestRustModuleConflictDoesNotExportForeignNames(t *testing.T) {
	files := map[string]string{
		"Cargo.toml":     "[package]\nname='ink'\nversion='0.1.0'\nedition='2021'",
		"src/lib.rs":     "mod api; mod other;\npub fn a() { api::paint(); }\npub fn b() { other::paint(); }",
		"src/api.rs":     "pub use crate::other::paint;",
		"src/api/mod.rs": "pub fn paint(){}",
		"src/other.rs":   "pub fn paint(){}",
	}
	e, full := virtualRust(t, files, "src/lib.rs", true)
	for _, method := range []string{"definition", "declaration"} {
		rustBinding(t, e, full("src/lib.rs"), method, strings.Split(files["src/lib.rs"], "\npub fn b")[0], "paint", "")
		rustBinding(t, e, full("src/lib.rs"), method, files["src/lib.rs"], "paint", full("src/other.rs"))
	}
}
