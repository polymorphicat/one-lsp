package lexical

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func TestRustModulesRequireDeclarations(t *testing.T) {
	const root = "file:///src/"
	const app = root + "lib.rs"
	const api = root + "api/mod.rs"
	const detail = root + "api/detail.rs"
	const caller = "mod api; pub fn f() { crate::api::detail::run(); }"
	at := protocol.Position{Character: uint32(strings.Index(caller, "run"))}
	for _, cached := range []bool{false, true} {
		files := map[string]string{
			app: caller, api: "pub mod detail;", detail: "pub fn run() {}",
			root + "other.rs": "pub fn run() {}",
		}
		idx := namespaceProject(t, files, cached)
		check := func(want int) {
			t.Helper()
			hits := idx.Definition(app, at)
			if len(hits) != want || want > 0 && (hits[0].URI != detail || hits[0].Range.Start.Character != 7) {
				t.Fatalf("cached=%v got %v, expected %d targets", cached, hits, want)
			}
		}
		check(1)
		for _, text := range []string{
			"", "use crate::api::detail;", "mod detail {}", "mod detail; mod detail;",
			"#[path = \"other.rs\"] mod detail;", "#[cfg(feature=\"extra\")] mod detail;",
			"fn other(){ mod detail; }",
		} {
			if err := idx.Update(api, []byte(text)); err != nil {
				t.Fatal(err)
			}
			check(0)
		}
		idx.Remove(api)
		check(0)
		if err := idx.Update(api, []byte(files[api])); err != nil {
			t.Fatal(err)
		}
		check(1)
		for _, path := range []string{root + "api.rs", root + "api/detail/mod.rs"} {
			if err := idx.Update(path, []byte("pub fn run() {}")); err != nil {
				t.Fatal(err)
			}
			check(0)
			idx.Remove(path)
			check(1)
		}
	}
}

func TestRustColdModulePaths(t *testing.T) {
	root := t.TempDir()
	path := func(name string) string { return filepath.Join(root, "src", name) }
	const caller = "mod api; fn main() { api::ping(); }"
	const reexport = "pub use crate::api::detail::{call as ping};"
	input := map[string]string{
		path("main.rs"): caller, path("api/mod.rs"): "mod detail; " + reexport,
		path("api/detail.rs"): "pub fn call() {}",
	}
	query := protocol.Position{Character: uint32(strings.Index(caller, "ping"))}
	for _, conflict := range []string{"", "api.rs", "api/detail/mod.rs", "undeclared"} {
		idx := New(root)
		idx.SetManifest(func(file string) bool {
			_, ok := input[file]
			return ok || file == path(conflict)
		})
		load := func(file string) {
			body, ok := input[file]
			if !ok || conflict != "" && file == path("api/detail.rs") {
				t.Fatalf("read unproven path %q for %q", file, conflict)
			}
			if file == path("api/mod.rs") && conflict == "undeclared" {
				body = reexport
			}
			if err := idx.Update(protocol.FileURI(file), []byte(body)); err != nil {
				t.Fatal(err)
			}
		}
		load(path("main.rs"))
		got := idx.FollowImport(path("main.rs"), query, load)
		hits := idx.Definition(protocol.FileURI(path("main.rs")), query)
		if conflict == "" {
			if got.URI != protocol.FileURI(path("api/detail.rs")) || got.Range.Start.Character != 7 || len(hits) != 1 || hits[0] != got {
				t.Fatalf("inconsistent cold binding: %+v, %v", got, hits)
			}
		} else if got.URI != "" || len(hits) != 0 {
			t.Fatalf("invalid jump for %s: %+v, %v", conflict, got, hits)
		}
	}
}

func TestRustReferencesLoadOnlyDeclaringModules(t *testing.T) {
	root := t.TempDir()
	path := func(name string) string { return filepath.Join(root, "src", name) }
	files := map[string]string{
		path("lib.rs"):      "mod api; mod client; mod noise;",
		path("api/mod.rs"):  "pub mod item;",
		path("api/item.rs"): "pub fn paint() {}",
		path("client.rs"):   "pub fn run() { crate::api::item::paint(); }",
		path("noise.rs"):    "pub fn other() {}",
	}
	idx := New(root)
	idx.SetManifest(func(file string) bool { _, ok := files[file]; return ok })
	load := func(file string) {
		t.Helper()
		if err := idx.Update(protocol.FileURI(file), []byte(files[file])); err != nil {
			t.Fatal(err)
		}
	}
	// The initial spelling search has only found the definition and use.
	load(path("api/item.rs"))
	load(path("client.rs"))
	uri := protocol.FileURI(path("api/item.rs"))
	at := protocol.Position{Character: 7}
	def := idx.Definition(uri, at)
	if len(def) != 1 || !idx.RustReferenceNames(def[0], load)["paint"] {
		t.Fatalf("lost definition %v", def)
	}
	refs := idx.References(t.Context(), uri, at, false)
	if idx.FileCount() != 4 || len(refs) != 1 || refs[0].URI != protocol.FileURI(path("client.rs")) {
		t.Fatalf("loaded %d files, references %v", idx.FileCount(), refs)
	}
}
