package rust

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

const sdkPrivateDir = "vendor/table-1.0.0/"

func sdkFixture(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	write := func(path, text string) {
		path = filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	sum := strings.Repeat("1", 64)
	write("Cargo.lock", `[[package]]
name="std"
version="0.0.0"
dependencies=["table"]
[[package]]
name="table"
version="1.0.0"
source="`+cratesIO+`"
checksum="`+sum+`"`)
	write("core/src/lib.rs", "")
	write("alloc/src/lib.rs", "")
	write("std/src/lib.rs", "pub use table::index::lookup;")
	write("std/Cargo.toml", `[package]
name="std"
version="0.0.0"
[dependencies]
table={version="1",default-features=false,features=["rustc-dep-of-std"]}`)
	sums := map[string]string{}
	for path, data := range map[string]string{
		"Cargo.toml": `[package]
name="table"
version="1.0.0"
edition="2021"
[features]
default=["unused"]
unused=[]
rustc-dep-of-std=["core","index"]
index=[]
[dependencies]
core={package="rustc-std-workspace-core",version="1",optional=true}`,
		"src/lib.rs":   `#[cfg(feature="index")] pub mod index;`,
		"src/index.rs": "pub fn lookup() {}",
	} {
		write(sdkPrivateDir+path, data)
		sums[path] = fmt.Sprintf("%x", sha256.Sum256([]byte(data)))
	}
	data, err := json.Marshal(map[string]any{"package": sum, "files": sums})
	if err != nil {
		t.Fatal(err)
	}
	write(sdkPrivateDir+".cargo-checksum.json", string(data))
	return root
}

func TestSDKVendorsArePrivateAndVerified(t *testing.T) {
	for _, tc := range []struct{ name, path, from, to string }{
		{"valid", "", "", ""},
		{"wrong edge", "Cargo.lock", `dependencies=["table"]`, `dependencies=["other"]`},
		{"wrong version", "std/Cargo.toml", `version="1"`, `version="2"`},
		{"wrong checksum", "Cargo.lock", strings.Repeat("1", 64), strings.Repeat("2", 64)},
		{"changed manifest", sdkPrivateDir + "Cargo.toml", "2021", "2018"},
		{"changed source", sdkPrivateDir + "src/index.rs", "lookup", "fake"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := sdkFixture(t)
			if tc.path != "" {
				path := filepath.Join(root, tc.path)
				data, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(strings.Replace(string(data), tc.from, tc.to, 1)), 0600); err != nil {
					t.Fatal(err)
				}
			}
			p := project{Crates: []crate{{Name: "app", Deps: map[string]string{}}}}
			if !p.addSDK(root) {
				t.Fatal("lost basic SDK")
			}
			byName := map[string]crate{}
			for _, k := range p.Crates {
				byName[k.Name] = k
			}
			if byName["app"].Deps["table"] != "" {
				t.Fatal("private dependency exposed to app")
			}
			table := byName["table"]
			if tc.path != "" {
				if table.Root != "" || byName["std"].Deps["table"] != "" || len(p.Files) != 3 {
					t.Fatal("loaded an incomplete SDK dependency")
				}
				return
			}
			if table.Root == "" || byName["std"].Deps["table"] != table.Root || table.Deps["core"] != byName["core"].Root || !slices.Equal(table.Features, []string{"core", "index", "rustc-dep-of-std"}) {
				t.Fatalf("incorrect SDK graph: %+v", p.Crates)
			}
			if !slices.ContainsFunc(p.Files, func(s source) bool {
				return s.URI == protocol.FileURI(filepath.Join(root, sdkPrivateDir, "src/index.rs")) && s.Text == "pub fn lookup() {}"
			}) {
				t.Fatal("missing verified source")
			}
		})
	}
}

func TestSDKVendorBudgetIsAtomic(t *testing.T) {
	root := sdkFixture(t)
	for _, budget := range []struct {
		files int
		bytes int64
	}{{1, maxSDKBytes}, {maxSDKFiles, 32}} {
		std := crate{Name: "std", Deps: map[string]string{"core": "/sdk/core/src/lib.rs"}}
		var p project
		p.addSDKVendors(root, []crate{std}, budget.files, budget.bytes)
		if len(p.Files) != 0 || len(p.Crates) != 0 || std.Deps["table"] != "" {
			t.Fatalf("partial package at %+v", budget)
		}
	}
}
