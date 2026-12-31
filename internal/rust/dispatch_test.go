//go:build rust_analyzer

package rust

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func TestRustCallDoesNotResolveToSameNamedField(t *testing.T) {
	root := t.TempDir()
	lib, model, manifest := filepath.Join(root, "src/lib.rs"), filepath.Join(root, "src/model.rs"), filepath.Join(root, "Cargo.toml")
	lines := []string{
		"mod model;",
		"macro_rules! pass { ($e:expr) => { $e }; }",
		"pub fn run(device: model::Device) {",
		"    let _ = device.status;",
		"    (device.callback)();",
		"    device.status();",
		"    device.callback();",
		"    pass!(device.status());",
		"}",
	}
	files := map[string]string{
		manifest: cargo + "'app'",
		lib:      strings.Join(lines, "\n"),
		model: `pub struct Device {
    pub status: u32,
    pub callback: fn(),
}
#[cfg(enabled)]
impl Device {
    pub fn status(&self) {}
}`,
	}
	var e Engine
	defer e.Close()
	load := func(opts Options) {
		t.Helper()
		if err := e.LoadWithOptions(root, lib, []string{lib, model, manifest}, func(p string) ([]byte, error) {
			return []byte(files[p]), nil
		}, "", opts); err != nil {
			t.Fatal(err)
		}
	}
	check := func(line int, method, target string, want ...uint32) {
		t.Helper()
		name := "status"
		if strings.Contains(lines[line], "callback") {
			name = "callback"
		}
		pos := protocol.Position{Line: uint32(line), Character: uint32(strings.Index(lines[line], name))}
		raw, state := e.Query(lib, Request{Method: "textDocument/" + method, Position: pos})
		var hits []protocol.Location
		if err := json.Unmarshal(raw, &hits); err != nil {
			t.Fatalf("%s: %v (%+v)", method, err, state)
		}
		var got []uint32
		for _, hit := range hits {
			if hit.URI != protocol.FileURI(target) {
				t.Fatalf("unexpected target: %s", raw)
			}
			got = append(got, hit.Range.Start.Line)
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s on %q: want lines %v, got %s", method, lines[line], want, raw)
		}
	}
	load(Options{})
	check(3, "definition", model, 1)
	check(4, "definition", model, 2)
	check(3, "references", lib, 3)
	check(4, "references", lib, 4)
	for _, line := range []int{5, 6, 7} {
		check(line, "definition", model)
		check(line, "references", lib)
	}
	load(Options{Cfgs: []string{"enabled"}})
	check(3, "definition", model, 1)
	check(3, "references", lib, 3)
	check(5, "definition", model, 6)
	check(7, "definition", model, 6)
	check(5, "references", lib, 5, 7)
}
