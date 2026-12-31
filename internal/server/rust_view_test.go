//go:build rust_analyzer

package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

// Two clients can share the same disk scan while selecting incompatible
// Cargo features, test configuration and unsaved overlays.
func TestRustSessionFeatureIsolation(t *testing.T) {
	root := t.TempDir()
	t.Setenv("RUST_SRC_PATH", filepath.Join(root, "missing-sdk"))
	if err := os.Mkdir(filepath.Join(root, "src"), 0700); err != nil {
		t.Fatal(err)
	}
	const source = `#[cfg(feature="numbers")] fn take(_:i32) {}
#[cfg(not(feature="numbers"))] fn take(_:bool) {}
pub fn run() { take(2); }
#[cfg(test)] fn checking() { let _: bool = 3; }
#[cfg(local_mode)] fn chosen() { let _: bool = 3; }
#[cfg(not(local_mode))] fn fallback() { let _: bool = 3; }`
	path := filepath.Join(root, "src/lib.rs")
	for name, text := range map[string]string{path: source, filepath.Join(root, "Cargo.toml"): "[package]\nname='views'\nedition='2021'\n[features]\nnumbers=[]"} {
		if err := os.WriteFile(name, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	pool := &Pool{}
	client := func(features, tests bool, mode string) *session {
		s := &session{workspace: *memoryWorkspace(pool)}
		var init params
		init.RootURI = fileURI(root)
		init.Options.Languages = []string{"rust"}
		init.Options.DisableCache = true
		init.Options.Cargo.AllFeatures = features
		init.Options.Cargo.Cfgs = []string{mode}
		init.Options.Cfg.SetTest = tests
		if _, failure := s.initialize(init); failure != nil {
			t.Fatal(failure)
		}
		return s
	}
	uri := fileURI(path)
	check := func(s *session, want ...uint32) {
		t.Helper()
		raw, state := s.rustQuery(uri, "textDocument/diagnostic", params{})
		var items []protocol.Diagnostic
		if err := json.Unmarshal(raw, &items); err != nil {
			t.Fatalf("%+v: %v", state, err)
		}
		var lines []uint32
		for _, d := range items {
			if d.Code == "E0308" {
				lines = append(lines, d.Range.Start.Line)
			}
		}
		slices.Sort(lines)
		if !slices.Equal(lines, want) {
			t.Fatalf("want %v, got %v: %s", want, lines, raw)
		}
	}
	a, b := client(false, false, "local_mode"), client(true, true, "!local_mode")
	defer a.close()
	defer b.close()
	check(a, 2, 4)
	check(b, 3, 5)
	if len(pool.files) == 0 {
		t.Fatal("expected shared saved scans")
	}
	a.changeDocument("textDocument/didOpen", params{Document: document{URI: uri, Version: 2, Text: "pub fn run() {}"}})
	check(a)
	check(b, 3, 5)
	a.close()
	if a.rust.Status() != nil || b.rust.Status() == nil {
		t.Fatal("closing A must release only A's Rust database")
	}
	check(b, 3, 5)
	b.close()
	if b.rust.Status() != nil || len(pool.files) != 0 {
		t.Fatal("Rust database or shared scans retained after both clients closed")
	}
}

func TestInvalidRustCfgDoesNotInitializeSession(t *testing.T) {
	s := &session{workspace: *memoryWorkspace(&Pool{})}
	defer s.close()
	var init params
	init.Options.Cargo.Cfgs = []string{"mode", "!mode"}
	_, failure := s.initialize(init)
	if failure == nil || failure.Code != -32602 || s.initialized || s.rust.Status() != nil {
		t.Fatalf("invalid Rust flags accepted: %+v", failure)
	}
	init.Options.Cargo.Cfgs = []string{"mode"}
	if _, failure := s.initialize(init); failure != nil {
		t.Fatalf("cannot retry valid initialization: %+v", failure)
	}
}

// A file in a dependency can become the next target without a didOpen or
// didClose notification in between. Its dev dependencies belong to that target.
func TestRustNavigationSwitchesToDependencyTarget(t *testing.T) {
	root := t.TempDir()
	t.Setenv("RUST_SRC_PATH", filepath.Join(root, "missing-sdk"))
	files := map[string]string{
		"app/Cargo.toml":       "[package]\nname='app'\nedition='2021'\n[dependencies]\nmodel={path='../model'}",
		"model/Cargo.toml":     "[package]\nname='model'\nedition='2021'\n[dev-dependencies]\ntools={path='../tools'}",
		"tools/Cargo.toml":     "[package]\nname='tools'\nedition='2021'",
		"model/src/lib.rs":     "pub fn value() {}",
		"tools/src/lib.rs":     "pub fn value() {}",
		"app/src/lib.rs":       "pub fn run() { model::value(); }",
		"model/tests/check.rs": "pub fn run() { tools::value(); }",
		"model/src/main.rs":    "fn main() { tools::value(); }",
	}
	for name, text := range files {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	s := &session{workspace: *memoryWorkspace(&Pool{})}
	defer s.close()
	var init params
	init.RootURI = fileURI(root)
	init.Options.Languages = []string{"rust"}
	init.Options.DisableCache = true
	if _, failure := s.initialize(init); failure != nil {
		t.Fatal(failure)
	}
	query := func(path, method string) []protocol.Location {
		t.Helper()
		pos := protocol.Position{Character: uint32(strings.Index(files[path], "value"))}
		raw, state := s.rustQuery(fileURI(filepath.Join(root, path)), "textDocument/"+method, params{Position: pos})
		var hits []protocol.Location
		if err := json.Unmarshal(raw, &hits); err != nil {
			t.Fatalf("%s %s: %v (%+v)", method, path, err, state)
		}
		return hits
	}
	for _, tc := range []struct{ from, want string }{
		{"app/src/lib.rs", "model/src/lib.rs"},
		{"model/tests/check.rs", "tools/src/lib.rs"},
		{"model/src/main.rs", ""},
		{"app/src/lib.rs", "model/src/lib.rs"},
		{"model/tests/check.rs", "tools/src/lib.rs"},
	} {
		hits := query(tc.from, "definition")
		if tc.want == "" {
			if len(hits) != 0 {
				t.Errorf("dev dependency leaked into %s: %v", tc.from, hits)
			}
			continue
		}
		if len(hits) != 1 || hits[0].URI != fileURI(filepath.Join(root, tc.want)) {
			t.Errorf("from %s want %q, got %v", tc.from, tc.want, hits)
			continue
		}
		refs := query(tc.want, "references")
		if len(refs) != 1 || refs[0].URI != fileURI(filepath.Join(root, tc.from)) {
			t.Errorf("references from %s want only %q, got %v", tc.want, tc.from, refs)
		}
	}
	// A checkout can replace the binding of the same alias without changing
	// the caller or sending file notifications.
	const app = "app/src/lib.rs"
	const manifest = "app/Cargo.toml"
	doc := params{Document: document{URI: fileURI(filepath.Join(root, app)), Text: files[app], Version: 1}}
	for _, target := range []string{"model", "tools", "model"} {
		config := strings.Replace(files[manifest], "path='../model'", "package='"+target+"', path='../"+target+"'", 1)
		if err := os.WriteFile(filepath.Join(root, manifest), []byte(config), 0600); err != nil {
			t.Fatal(err)
		}
		s.changeDocument("textDocument/didOpen", doc)
		at := params{Document: doc.Document, Position: protocol.Position{Character: uint32(strings.Index(files[app], "value"))}}
		result, failure := s.query(request{Method: "textDocument/definition"}, at)
		if failure != nil {
			t.Fatal(failure)
		}
		raw, err := json.Marshal(result)
		if err != nil {
			t.Fatal(err)
		}
		var hits []protocol.Location
		if err := json.Unmarshal(raw, &hits); err != nil {
			t.Fatal(err)
		}
		if len(hits) != 1 || hits[0].URI != fileURI(filepath.Join(root, target, "src/lib.rs")) {
			t.Fatalf("reopened with dependency %s: %v", target, hits)
		}
		s.changeDocument("textDocument/didClose", doc)
	}
}

func TestRustUnchangedCloseAndReopen(t *testing.T) {
	root := t.TempDir()
	t.Setenv("RUST_SRC_PATH", filepath.Join(root, "missing-sdk"))
	app := filepath.Join(root, "lib.rs")
	model := filepath.Join(root, "model.rs")
	const code = "mod model; pub fn run() { model::active(); }"
	const original = "pub fn active() {}"
	for path, text := range map[string]string{app: code, model: original, filepath.Join(root, "Cargo.toml"): "[package]\nname='demo'\nedition='2021'\n[lib]\npath='lib.rs'"} {
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	s := &session{workspace: *memoryWorkspace(&Pool{})}
	defer s.close()
	var init params
	init.RootURI = fileURI(root)
	init.Options.Languages = []string{"rust"}
	init.Options.DisableCache = true
	init.Options.IndexMode = "onDemand"
	if _, failure := s.initialize(init); failure != nil {
		t.Fatal(failure)
	}
	change := func(method, path, text string) {
		s.changeDocument("textDocument/"+method, params{Document: document{URI: fileURI(path), Text: text, Version: 1}})
	}
	check := func(want int) {
		t.Helper()
		raw, state := s.rustQuery(fileURI(app), "textDocument/definition", params{Position: protocol.Position{Character: uint32(strings.Index(code, "active"))}})
		var hits []protocol.Location
		if err := json.Unmarshal(raw, &hits); err != nil || len(hits) != want || len(hits) > 0 && hits[0].URI != fileURI(model) {
			t.Fatalf("expected %d definitions, got %s (%+v)", want, raw, state)
		}
	}
	change("didOpen", app, code)
	check(1)
	change("didClose", app, "")
	if s.rust.PendingClose() == nil || s.rust.Status() != nil {
		t.Fatal("expected a detached graph")
	}
	before := s.rust.PendingClose()
	query := params{Document: document{URI: fileURI(app)}, Position: protocol.Position{Character: uint32(strings.Index(code, "active"))}}
	if _, failure := s.query(request{Method: "textDocument/definition"}, query); failure != nil {
		t.Fatal(failure)
	}
	if s.rust.PendingClose() == nil || s.rust.PendingClose() == before || s.rust.Status() != nil {
		t.Fatal("a late query must refresh idle expiry")
	}
	change("didOpen", model, original)
	if s.rust.PendingClose() != nil || s.rust.Status() == nil {
		t.Fatal("clean switch rebuilt the graph")
	}
	check(1)
	change("didClose", model, "")
	if _, ok := s.rustColdLocations("textDocument/definition", fileURI(app), query); !ok {
		t.Fatal("expected a fresh lexical binding")
	}
	if err := os.WriteFile(model, []byte("pub fn absent() {}"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.rustColdLocations("textDocument/definition", fileURI(app), query); ok {
		t.Fatal("used stale disk coordinates for a closed declaration")
	}
	change("didOpen", app, code)
	if s.rust.Status() != nil {
		t.Fatal("graph survived a silent disk change")
	}
	check(0)
	change("didClose", app, "")
	s.invalidateDiskSource(model)
	if s.rust.PendingClose() != nil {
		t.Fatal("watch event retained a closed graph")
	}
	change("didOpen", app, code+" // edit")
	check(0)
	change("didClose", app, "")
	if s.rust.PendingClose() != nil || s.rust.Status() != nil {
		t.Fatal("kept an unsaved overlay")
	}
	if err := os.Remove(model); err != nil {
		t.Fatal(err)
	}
	change("didOpen", app, code)
	check(0)
	change("didClose", app, "")
	if s.rust.PendingClose() != nil {
		t.Fatal("kept a graph with a missing input")
	}
	if err := os.WriteFile(model, []byte(original), 0600); err != nil {
		t.Fatal(err)
	}
	change("didOpen", app, code)
	check(1)
	change("didClose", app, "")
	if s.rust.PendingClose() == nil {
		t.Fatal("expected detached graph before shutdown")
	}
	if _, failure := s.dispatch(request{Method: "shutdown"}); failure != nil {
		t.Fatal(failure)
	}
	if s.rust.PendingClose() != nil || s.rust.Status() != nil {
		t.Fatal("shutdown retained a graph")
	}
}
