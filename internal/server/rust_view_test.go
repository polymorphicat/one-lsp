//go:build rust_analyzer

package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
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
