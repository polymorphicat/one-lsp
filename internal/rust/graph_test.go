package rust

import (
	"path/filepath"
	"slices"
	"testing"
)

// The dependency graph can be exercised without linking rust-analyzer.
// A late request through a longer path must revisit an existing crate.
func TestCargoGraphForwardsLateFeatures(t *testing.T) {
	root := t.TempDir()
	f := func(p string) string { return filepath.Join(root, p) }
	manifestFor := func(name, body string) string { return "[package]\nname='" + name + "'\nedition='2021'\n" + body }
	config := map[string]string{
		f("Cargo.toml"):   manifestFor("app", "[dependencies]\na={path='a'}\nb={path='b'}"),
		f("a/Cargo.toml"): manifestFor("a", "[features]\nextra=['dep:c']\n[dependencies]\nc={path='../c',optional=true}"),
		f("b/Cargo.toml"): manifestFor("b", "[dependencies]\na={path='../a',features=['extra']}"),
		f("c/Cargo.toml"): manifestFor("c", ""),
	}
	var paths []string
	for path := range config {
		paths = append(paths, path, filepath.Join(filepath.Dir(path), "src/lib.rs"))
	}
	in, err := collectInputs(root, f("src/lib.rs"), paths, func(path string) ([]byte, error) {
		text, ok := config[path]
		if !ok {
			t.Fatalf("unexpected source read %q", path)
		}
		return []byte(text), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	p, reason := in.resolve()
	if reason != "" || len(p.Crates) != 4 {
		t.Fatal(reason, p.Crates)
	}
	for _, k := range p.Crates {
		if k.Name == "a" && slices.Contains(k.Features, "extra") && k.Deps["c"] == "/src/c/src/lib.rs" {
			return
		}
	}
	t.Fatal(p.Crates)
}
