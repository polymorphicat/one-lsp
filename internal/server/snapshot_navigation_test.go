package server

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	"github.com/polymorphicat/one-lsp/internal/rust"
)

func pinNavigation(t *testing.T, files map[string]string, unlisted string) (*snapshot, func(string, string)) {
	t.Helper()
	root := t.TempDir()
	write := func(name, text string) {
		t.Helper()
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	ids := blobManifest{}
	for name, text := range files {
		write(name, text)
		if name != unlisted {
			ids[name] = fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("blob %d\x00%s", len(text), text))))
		}
	}
	s := &snapshot{}
	init := snapshotRequest(t, s, "initialize", obj{"initializationOptions": obj{
		"indexMode": onDemand, "snapshotRootUri": fileURI(root), "gitBlobs": ids, "referenceCoverageVersion": 1,
	}}, 0).(obj)
	t.Cleanup(s.release)
	for _, method := range []string{"definition", "declaration", "typeDefinition", "implementation", "references"} {
		if init["capabilities"].(obj)[method+"Provider"] != true {
			t.Fatalf("missing %s provider", method)
		}
	}
	snapshotRequest(t, s, "initialized", nil, 0)
	return s, write
}

func TestPinnedSnapshotRetriesLateTypeDependency(t *testing.T) {
	const api = "class Pen:\n    pass\n"
	const caller = "from api import Pen\n\ndef use(p: Pen):\n    return p\n"
	s, write := pinNavigation(t, map[string]string{"caller.py": caller, "api.py": api}, "")
	at := snapshotQuery(s.uri("caller.py"), 3, 11)
	// Python loads the annotation's source inside the provider, after
	// preparation has finished. No other request intervenes before retry.
	write("api.py", "class Other:\n    pass\n")
	for range 2 {
		snapshotRequest(t, s, "textDocument/typeDefinition", at, -32003)
	}
	write("api.py", api)
	got := snapshotRequest(t, s, "textDocument/typeDefinition", at, 0).([]protocol.Location)
	if len(got) != 1 || got[0].URI != s.uri("api.py") || got[0].Range.Start != (protocol.Position{Line: 0, Character: 6}) || s.manifest.failed != 0 {
		t.Fatalf("%v, status %v", got, s.stats())
	}
}

func TestRustNestedModuleWithoutManifest(t *testing.T) {
	if !rust.Available {
		t.Skip("requires embedded Rust analysis")
	}
	for _, pinned := range []bool{false, true} {
		for _, declared := range []bool{false, true} {
			t.Run(fmt.Sprintf("pinned=%v/declared=%v", pinned, declared), func(t *testing.T) {
				files := map[string]string{
					"src/main.rs":       "mod api;\nfn main() { api::ping(); }\n",
					"src/api/mod.rs":    "pub use crate::api::detail::{call as ping};",
					"src/api/detail.rs": "pub fn call() {}",
				}
				if declared {
					files["src/api/mod.rs"] = "mod detail;\n" + files["src/api/mod.rs"]
				}
				var s *snapshot
				if pinned {
					s, _ = pinNavigation(t, files, "")
				} else {
					s, _ = createSnapshot(t, files)
				}
				got := snapshotRequest(t, s, "textDocument/definition", snapshotQuery(s.uri("src/main.rs"), 1, 17), 0).([]protocol.Location)
				if !declared {
					if len(got) != 0 {
						t.Fatal("followed an undeclared module", got)
					}
					return
				}
				if len(got) != 1 || got[0].URI != s.uri("src/api/detail.rs") || got[0].Range.Start.Character != 7 {
					t.Fatal("missed re-export", got)
				}
			})
		}
	}
}

func TestPinnedNavigationUsesOnlyManifest(t *testing.T) {
	for _, tc := range []struct {
		name, caller, body, unlisted, call, typeUse string
		files                                       map[string]string
	}{
		{"go", "use.go", "red.go", "other.go", "Draw()", "p.Draw", map[string]string{
			"go.mod":   "module test.local/ink\ngo 1.23\n",
			"use.go":   "package ink\ntype Pen interface{ Draw() }\nfunc paint(p Pen){ p.Draw() }",
			"red.go":   "package ink\ntype Red struct{}\nfunc (Red) Draw(){}",
			"other.go": "package ink\ntype Other struct{}\nfunc (Other) Draw(){}",
		}},
		{"rust", "src/lib.rs", "src/red.rs", "src/other.rs", "draw()", "p.draw", map[string]string{
			"Cargo.toml":   "[package]\nname='ink'\nversion='1.0.0'\nedition='2021'\n",
			"src/lib.rs":   "mod red; mod other;\npub trait Pen { fn draw(&self); }\npub fn paint(p:&dyn Pen){ p.draw(); }",
			"src/red.rs":   "pub struct Red;\nimpl crate::Pen for Red { fn draw(&self){} }",
			"src/other.rs": "pub struct Other;\nimpl crate::Pen for Other { fn draw(&self){} }",
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.name == "rust" && !rust.Available {
				t.Skip("requires embedded Rust analysis")
			}
			s, write := pinNavigation(t, tc.files, tc.unlisted)
			line := strings.Split(tc.files[tc.caller], "\n")[2]
			at := func(word string) obj {
				i := strings.Index(line, word)
				if i < 0 {
					t.Fatalf("missing %q", word)
				}
				return snapshotQuery(s.uri(tc.caller), 2, i)
			}
			check := func(method string, q obj, want string) {
				t.Helper()
				hits := snapshotRequest(t, s, "textDocument/"+method, q, 0).([]protocol.Location)
				if len(hits) != 1 || hits[0].URI != s.uri(want) {
					t.Fatalf("%s: %v, want only %s", method, hits, want)
				}
			}
			call := at(tc.call)
			// The directory contains another implementation. Never use it,
			// even if the authorized file is stale or the caller imports it.
			write(tc.body, "\n"+tc.files[tc.body])
			snapshotRequest(t, s, "textDocument/implementation", call, -32003)
			write(tc.body, tc.files[tc.body])
			check("implementation", call, tc.body)
			check("definition", call, tc.caller)
			check("declaration", call, tc.caller)
			use := at(tc.typeUse)
			check("typeDefinition", use, tc.caller)
			refs := snapshotRequest(t, s, "textDocument/references", use, 0).([]protocol.Location)
			meta := snapshotRequest(t, s, "oneLsp/referencesWithCoverage", use, 0).(obj)
			if len(refs) != 1 || !slices.Equal(refs, meta["locations"].([]protocol.Location)) || meta["coverage"].(obj)["symbolResolved"] != true {
				t.Fatalf("plain %v, with coverage %v", refs, meta)
			}
			snapshotRequest(t, s, "textDocument/implementation", snapshotQuery(s.uri(tc.unlisted), 0, 0), -32602)
			if tc.name == "rust" && s.rust.Status() == nil {
				t.Fatal("expected active Rust engine")
			}
			snapshotRequest(t, s, "shutdown", nil, 0)
			if s.rust.Status() != nil || s.handle != nil || s.manifest != nil {
				t.Fatal("snapshot retained inputs after shutdown")
			}
		})
	}
}
