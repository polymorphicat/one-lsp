package lexical

import (
	"slices"
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	"github.com/polymorphicat/one-lsp/internal/syntax"
)

func TestECMAWildcardReexports(t *testing.T) {
	for _, ext := range []string{".ts", ".js"} {
		t.Run(ext, func(t *testing.T) {
			const lib = "export function run() {}\nexport default function hidden() {}"
			const main = "import hidden, {start as go} from './api.js';\ngo(); hidden();\nfunction inside(go) {go()}\nimport * as api from './api.js';\napi.start();"
			const bridge = "export {run as start} from './lib.js'"
			module := func(name string) string { return "file:///src/" + name + ext }
			files := map[string]string{
				module("lib"):    lib,
				module("api"):    "export * from './left.js'; export * from './right.js'; export * from './lib.js'",
				module("left"):   "export * from './api.js'; export * from './bridge.js'",
				module("right"):  "export * from './bridge.js'",
				module("bridge"): bridge,
				module("main"):   main,
				module("other"):  "export function start() {}",
			}
			query := protocol.Position{Line: 1}
			def := protocol.Position{Character: 16}
			for _, cached := range []bool{false, true} {
				idx := namespaceProject(t, files, cached)
				check := func(at protocol.Position, target string) {
					t.Helper()
					got := idx.Definition(module("main"), at)
					if target == "" && len(got) == 0 || target != "" && len(got) == 1 && got[0].URI == module(target) && got[0].Range.Start == def {
						return
					}
					t.Fatalf("cached=%v at=%v want=%q got=%v", cached, at, target, got)
				}
				check(query, "lib")
				check(protocol.Position{Line: 4, Character: 4}, "lib")
				check(protocol.Position{Line: 1, Character: 7}, "") // default is never forwarded
				got := idx.References(t.Context(), module("lib"), def, false)
				if len(got) != 6 || slices.ContainsFunc(got, func(r protocol.Location) bool {
					return r.URI == module("main") && r.Range.Start.Line == 2
				}) {
					t.Fatalf("shadowed or missing references: %v", got)
				}
				for _, tc := range []struct{ body, target string }{
					{"export * from './bridge.js'; export * from './other.js'", ""},
					{"export * from './other.js'; export * from './bridge.js'", ""},
					{"export * from './bridge.js'; export * from './other.js'; export {start} from './other.js'", "other"},
					{"export * from './bridge.js'; export * from './missing.js'", ""},
					{"export * as tools from './bridge.js'", ""},
					{"export * from './bridge.js'", "lib"},
				} {
					if err := idx.Update(module("api"), []byte(tc.body)); err != nil {
						t.Fatal(err)
					}
					check(query, tc.target)
				}
				idx.Remove(module("lib"))
				check(query, "")
			}
		})
	}
}

func TestTypeScriptShadowedImports(t *testing.T) {
	const src = "import { run } from './lib';\nconst f = function run() { return run(); };\nconst C = class run { f() { return new run(); } };\nfunction nested() { if (ok) { var run = f; } run(); }\nconst x = <run/>;\nrun();"
	const app = "file:///src/use.tsx"
	const lib = "file:///src/lib.ts"
	idx := namespaceProject(t, map[string]string{app: src, lib: "export function run() {}"}, false)
	pos := syntax.Positions([]byte(src))
	for _, needle := range []string{"return run", "new run", "} run();"} {
		at := pos(strings.Index(src, needle) + strings.Index(needle, "run"))
		got := idx.Definition(app, at)
		if len(got) != 1 || got[0].URI != app || got[0].Range.Start.Line != at.Line {
			t.Fatalf("local binding %s: %v", needle, got)
		}
	}
	refs := idx.References(t.Context(), lib, protocol.Position{Character: 16}, false)
	if len(refs) != 2 || refs[0].Range.Start.Line != 0 || refs[1].Range.Start.Line != 5 {
		t.Fatalf("unexpected import references %v", refs)
	}
}

func TestECMAAnonymousDefaultIdentity(t *testing.T) {
	for _, ext := range []string{".ts", ".js"} {
		t.Run(ext, func(t *testing.T) {
			const src = "/*🌿*/ export /* keyword */ default () => 1;"
			const client = "import show from './public.js';\nshow();\nfunction nested(show) { show() }"
			module := func(name string) string { return "file:///src/" + name + ext }
			paths := map[string]string{
				module("model"):  src,
				module("public"): "export {default} from './model.js'",
				module("main"):   client,
				module("other"):  "export default () => 2",
			}
			keyword := syntax.Positions([]byte(src))(strings.Index(src, "default"))
			for _, cached := range []bool{false, true} {
				idx := namespaceProject(t, paths, cached)
				at := protocol.Position{Line: 1}
				got := idx.Definition(module("main"), at)
				if len(got) != 1 || got[0].URI != module("model") || got[0].Range.Start != keyword {
					t.Fatalf("cached=%v: unexpected default binding: %v", cached, got)
				}
				statement, arrow, ok := idx.ECMADefaultRanges(got[0])
				pos := syntax.Positions([]byte(src))
				if !ok || statement.Start != pos(strings.Index(src, "export")) || arrow.Start != pos(strings.Index(src, "()")) {
					t.Fatalf("cached=%v: unexpected definition ranges: %v %v", cached, statement, arrow)
				}
				for _, include := range []bool{false, true} {
					refs := idx.References(t.Context(), module("main"), at, include)
					n := 3
					if include {
						n++
					}
					if len(refs) != n || slices.Contains(refs, got[0]) != include || slices.ContainsFunc(refs, func(r protocol.Location) bool { return r.URI == module("main") && r.Range.Start.Line == 2 }) {
						t.Fatalf("cached=%v include=%v: references=%v", cached, include, refs)
					}
				}
				if _, _, _, err := idx.RenameSites(t.Context(), module("model"), keyword, "run", func(uri string) (string, error) { return paths[uri], nil }); err == nil {
					t.Fatal("a default keyword is not an editable declaration")
				}
				if err := idx.Update(module("public"), []byte("export * from './model.js'")); err != nil {
					t.Fatal(err)
				}
				if got := idx.Definition(module("main"), at); len(got) != 0 {
					t.Fatalf("export * leaked an anonymous default: %v", got)
				}
			}
		})
	}
}

func TestECMANamespaceAliasDisplay(t *testing.T) {
	const use = "import /* 🌿 */ * as A from './model.js';\nimport * as B from './model.js';\nconst a = A, b = B;\nfunction inner(A) {return A.run()}\nB.run()"
	for _, ext := range []string{".ts", ".js"} {
		app, model := "file:///src/use"+ext, "file:///src/model"+ext
		pos := syntax.Positions([]byte(use))
		at := func(text string) protocol.Position { return pos(strings.Index(use, text)) }
		for _, cached := range []bool{false, true} {
			idx := namespaceProject(t, map[string]string{app: use, model: "export function run() {}"}, cached)
			for query, want := range map[string]string{"A,": "A from", "B;": "B from", "B.run": "B from", "A from": "", "A.run": "", "run()": ""} {
				span, ok := idx.ECMANamespaceAlias(protocol.FilePath(app), at(query))
				if ok != (want != "") || ok && span.Start != at(want) {
					t.Errorf("cached=%v %s alias at %s is %v, %v", cached, app, query, span, ok)
				}
			}
			// The underlying identity remains the module, including after restore.
			if defs := idx.Definition(app, at("B.run")); len(defs) != 1 || defs[0] != (protocol.Location{URI: model}) {
				t.Errorf("alias resolved to %v", defs)
			}
			if _, _, _, err := idx.RenameSites(t.Context(), app, at("B.run"), "Renamed", nil); err == nil {
				t.Error("namespace display range unexpectedly enabled rename")
			}
		}
	}
}
