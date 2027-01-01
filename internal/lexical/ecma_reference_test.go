package lexical

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

// Compare every location with an exhaustive lookup across the same index.
// Include both directions of a name change and alias chains across modules.
func TestECMAReferencePrefilter(t *testing.T) {
	const caller = "file:///src/app.ts"
	for _, tc := range []struct {
		name, model, mid, api, use string
	}{
		{"aliases", "export function work() {}", "export {work as go} from './model.js'", "export {go as run} from './mid.js'", "import {run as call} from './api';"},
		{"default", "export default function work() {}", "export {default as run} from './model.js'", "export * from './mid.js'", "import {run as call} from './api';"},
		{"exportDefault", "export function work() {}", "export * from './model.js'", "export {work as default} from './mid.js'", "import call from './api';"},
		{"commonJS", "module.exports = function work() {}", "export {default as go} from './model.js'", "export {go as run} from './mid.js'", "import {run as call} from './api';"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := map[string]string{
				caller:                 tc.use + "\ncall(); function local(call:any){call()}",
				"file:///src/model.js": tc.model, "file:///src/mid.ts": tc.mid, "file:///src/api.ts": tc.api,
				"file:///src/unrelated.ts": "export function run(){}; export function work(){}",
				"file:///src/other.ts":     "import {work as call} from './unrelated'; call();",
				"file:///other/app.ts":     "import {work} from './model';work()",
			}
			for _, disk := range []bool{false, true} {
				idx := namespaceProject(t, src, disk)
				at := protocol.Position{Line: 1}
				defs := idx.Definition(caller, at)
				if len(defs) != 1 || defs[0].URI != "file:///src/model.js" {
					t.Fatalf("expected one model declaration, got %v", defs)
				}
				for _, include := range []bool{false, true} {
					var want []protocol.Location
					for _, f := range idx.files {
						for _, r := range f.refs {
							site := protocol.Location{URI: f.uri, Range: r.span}
							if idx.resolve(f, r) == defs[0] && (include || site != defs[0]) {
								want = append(want, site)
							}
						}
					}
					sortLocations(want)
					got := idx.References(t.Context(), caller, at, include)
					if len(want) < 2 || !slices.Equal(got, want) {
						t.Fatalf("cached=%v declaration=%v got %v, exhaustive %v", disk, include, got, want)
					}
				}
			}
		})
	}
}

func BenchmarkECMAReferencesUnrelatedImports(b *testing.B) {
	idx := New("/src")
	add := func(name, src string) {
		if err := idx.Update("file:///src/"+name+".ts", []byte(src)); err != nil {
			b.Fatal(err)
		}
	}
	add("lib", "export function target(){}")
	var imports strings.Builder
	for i := range 20 {
		fmt.Fprintf(&imports, "import {side%d} from './helper%d';side%d();\n", i, i, i)
		add(fmt.Sprintf("helper%d", i), fmt.Sprintf("export function side%d(){}", i))
	}
	for i := range 400 {
		add(fmt.Sprintf("test%d", i), imports.String()+"import {target} from './lib';target()")
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if n := len(idx.References(b.Context(), "file:///src/lib.ts", protocol.Position{Character: 16}, false)); n != 800 {
			b.Fatalf("got %d references", n)
		}
	}
}
