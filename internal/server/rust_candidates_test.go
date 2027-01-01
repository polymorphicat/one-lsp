package server

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/lexical"
	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func TestRustDemandMatchesPreload(t *testing.T) {
	for _, tc := range []struct {
		title, caller, token, target string
		sources                      map[string]string
		jump                         int
	}{
		{
			title: "qualified grouped module", caller: "list.rs", token: "first", target: "block.rs", jump: 3,
			sources: map[string]string{
				"lib.rs":       "mod block; mod list; mod nested; mod cold;",
				"list.rs":      "use crate::block::{self as parts, Other}; use crate::cold::unrelated; fn run(){parts::first();}",
				"block.rs":     "pub fn first() {} pub struct Other;",
				"nested.rs":    "use crate::block::first as different; fn run(){different();}",
				"unrelated.rs": "fn first(){} fn local(){first();}",
			},
		},
		{
			title: "public aliases", caller: "main.rs", token: "shown", target: "origin.rs", jump: 4,
			sources: map[string]string{
				"main.rs":   "mod cold; mod api; mod origin; mod bridge; mod other; mod second; mod third; fn run(){crate::api::shown();}",
				"api.rs":    "pub use crate::bridge::{next as shown};",
				"bridge.rs": "pub use crate::origin::first as next;",
				"origin.rs": "pub fn first(){}",
				"other.rs":  "use crate::api::shown as local; fn run(){local();}",
				"second.rs": "pub use crate::api::shown as alternate;",
				"third.rs":  "fn another(){crate::second::alternate();}",
			},
		},
		{
			title: "textual macro", caller: "lib.rs", token: "alert!", target: "macros.rs", jump: 2,
			sources: map[string]string{
				"lib.rs":    "mod cold; #[macro_use] mod macros; fn f(){alert!();}",
				"macros.rs": "macro_rules! alert {()=>{}}",
				"other.rs":  "use crate::macros::alert as notice; fn another(){notice!();}",
			},
		},
		{
			title: "private local", caller: "main.rs", token: "item;", target: "main.rs", jump: 1,
			sources: map[string]string{"main.rs": "mod cold; fn run(){let item = 42; let value = item;}"},
		},
	} {
		t.Run(tc.title, func(t *testing.T) {
			root := t.TempDir()
			path := func(name string) string { return filepath.Join(root, "src", name) }
			contents := map[string]string{path("cold.rs"): "pub fn unrelated() {}"}
			for name, src := range tc.sources {
				contents[path(name)] = src
			}
			for i := 0; i < 40; i++ {
				contents[path(fmt.Sprintf("unused%d.rs", i))] = "fn unused(){}"
			}
			m := newManifest(onDemand)
			lazy, full := lexical.New(root), lexical.New(root)
			lazy.SetManifest(m.known)
			put := func(idx *lexical.Index, path string) {
				if err := idx.Update(fileURI(path), []byte(contents[path])); err != nil {
					t.Fatal(err)
				}
			}
			for file := range contents {
				m.discover(file)
				put(full, file)
			}
			scans := 0
			q := loadQuery{manifest: m, syntax: lazy, ctx: context.Background(), progress: func(string, int, int) {},
				peek: func(p string) ([]byte, error) { scans++; return []byte(contents[p]), nil },
				read: func(p string) { put(lazy, p); m.mark(p, protocol.Parsed) },
			}
			caller := path(tc.caller)
			at := protocol.Position{Character: uint32(strings.LastIndex(contents[caller], tc.token))}
			q.dependencies(caller, at)
			def := lazy.Definition(fileURI(caller), at)
			if len(def) != 1 || def[0].URI != fileURI(path(tc.target)) || m.loaded != tc.jump {
				t.Fatalf("definition %v loaded=%d", def, m.loaded)
			}
			target, point := filePath(def[0].URI), def[0].Range.Start
			check := func() {
				t.Helper()
				if !q.selectCallers(target, point) {
					t.Fatal("unexpected exhaustive fallback")
				}
				want := full.References(q.ctx, def[0].URI, point, false)
				got := lazy.References(q.ctx, def[0].URI, point, false)
				if len(want) == 0 || !slices.Equal(got, want) {
					t.Fatalf("got %v want %v", got, want)
				}
				if !q.pending(path("cold.rs")) || !q.pending(path("unused0.rs")) {
					t.Fatal("indexed unrelated file")
				}
			}
			check()
			before := scans
			check()
			if scans != before {
				t.Fatal("repeated disk scan")
			}
			if tc.title == "public aliases" {
				p := path("second.rs")
				contents[p] = "pub fn alternate() {}"
				put(full, p)
				q.read(p)
				check()
			}
		})
	}
}

func TestRustReverseSearchRetriesReadsAndTracksCargo(t *testing.T) {
	root := t.TempDir()
	path := func(name string) string { return filepath.Join(root, name) }
	inputs := map[string]string{
		path("left/src/lib.rs"):   "pub fn take() {}",
		path("right/src/lib.rs"):  "pub fn take() {}",
		path("app/src/bridge.rs"): "pub use toolkit::take as renamed;",
		path("app/src/main.rs"):   "mod bridge; fn main(){crate::bridge::renamed();}",
	}
	for i := 0; i < 35; i++ {
		inputs[path(fmt.Sprintf("other/src/unused%d.rs", i))] = "fn unrelated() {}"
	}
	m := newManifest(onDemand)
	idx := lexical.New(root)
	idx.SetManifest(m.known)
	w := workspace{manifest: m, syntax: idx}
	for p := range inputs {
		m.discover(p)
	}
	config := func(provider string) {
		name := path("app/Cargo.toml")
		src := []byte("[dependencies]\ntoolkit={path=\"../" + provider + "\"}")
		if _, err := w.indexFile(fileURI(name), src, true, fileKey(name, src)); err != nil {
			t.Fatal(err)
		}
	}
	unavailable := path("app/src/bridge.rs")
	q := loadQuery{manifest: m, syntax: idx, ctx: t.Context(), progress: func(string, int, int) {},
		peek: func(p string) ([]byte, error) {
			if p == unavailable {
				return nil, fmt.Errorf("revision mismatch")
			}
			return []byte(inputs[p]), nil
		},
		read: func(p string) {
			if p == unavailable {
				m.mark(p, protocol.Failed)
				return
			}
			if err := idx.Update(fileURI(p), []byte(inputs[p])); err != nil {
				t.Fatal(err)
			}
			m.mark(p, protocol.Parsed)
		},
	}
	search := func() []protocol.Location {
		p := path("left/src/lib.rs")
		at := protocol.Position{Character: 7}
		if !q.selectCallers(p, at) {
			t.Fatal("unexpected exhaustive fallback")
		}
		return idx.References(q.ctx, fileURI(p), at, false)
	}
	config("right")
	search()
	if m.failed != 1 || m.lastSearch != nil {
		t.Fatal("cached failed read")
	}
	unavailable = ""
	if got := search(); len(got) != 0 || m.failed != 0 || m.lastSearch == nil {
		t.Fatalf("bad retry %v", got)
	}
	config("left")
	if got := search(); !slices.ContainsFunc(got, func(loc protocol.Location) bool { return loc.URI == fileURI(path("app/src/main.rs")) }) {
		t.Fatalf("missing new alias %v", got)
	}
	w.remove(fileURI(path("app/Cargo.toml")))
	if got := search(); len(got) != 0 || m.lastSearch == nil {
		t.Fatalf("stale alias %v", got)
	}
}

func TestRustFirstReferenceSearchLoadsParentModules(t *testing.T) {
	root := t.TempDir()
	path := func(s string) string { return filepath.Join(root, "src", s) }
	files := map[string]string{
		path("lib.rs"):      "mod api; mod client;",
		path("api/mod.rs"):  "pub mod item;",
		path("api/item.rs"): "pub fn paint(){}",
		path("client.rs"):   "fn f(){ crate::api::item::paint(); }",
	}
	for i := 0; i < 42; i++ {
		files[path(fmt.Sprintf("other%d.rs", i))] = "fn none(){}"
	}
	m := newManifest(onDemand)
	idx := lexical.New(root)
	idx.SetManifest(m.known)
	for p := range files {
		m.discover(p)
	}
	q := loadQuery{manifest: m, syntax: idx, ctx: t.Context(), progress: func(string, int, int) {},
		peek: func(p string) ([]byte, error) { return []byte(files[p]), nil },
		read: func(p string) {
			if err := idx.Update(fileURI(p), []byte(files[p])); err != nil {
				t.Fatal(err)
			}
			m.mark(p, protocol.Parsed)
		},
	}
	target := path("api/item.rs")
	at := protocol.Position{Character: 7}
	if !q.selectCallers(target, at) {
		t.Fatal("expected on-demand callers")
	}
	got := idx.References(q.ctx, fileURI(target), at, false)
	if len(got) != 1 || got[0].URI != fileURI(path("client.rs")) || m.loaded != 4 {
		t.Fatalf("unexpected Rust references %#v (loaded %v)", got, m.loaded)
	}
}
