package lexical

import (
	"context"
	"maps"
	"path/filepath"
	"slices"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func TestECMACompilerAndRecoveryAgree(t *testing.T) {
	root := t.TempDir()
	parsed, recovery := New(root), New(root)
	files := map[string]string{
		"lib.ts":     "export function run(x: string) { return x }\nexport default class View {}",
		"bridge.mts": "export {run as send} from './lib.js'",
		"view.tsx":   "import View, {run as show} from './lib'\nimport * as ops from './bridge.mjs'\nconst label = '😀'; const v = <View>{show(label)}{ops.send(label)}</View>\nfunction nested(show: string) {return show}",
		"api.cjs":    "function act() {}\nmodule.exports = {call:act}",
		"client.jsx": "const {call: fn}=require('./api.cjs')\nfunction render(){return <span>{fn()}</span>}",
		"fn.js":      "exports.default = function task() {}",
	}
	for name, code := range files {
		path := filepath.Join(root, name)
		uri := protocol.FileURI(path)
		compiled := ScriptIndex{Index: parsed}.scanECMA(path, []byte(code))
		if compiled == nil {
			t.Fatalf("unexpected recovery for %s", name)
		}
		parsed.finish(uri, compiled)
		tree, err := recovery.scanTree(path, []byte(code))
		if err != nil {
			t.Fatal(err)
		}
		recovery.finish(uri, tree)
	}
	for path, old := range recovery.files {
		f := parsed.files[path]
		if !maps.Equal(old.exports, f.exports) || !slices.Equal(old.imports, f.imports) {
			t.Errorf("%s: got %v %v, want %v %v", path, f.exports, f.imports, old.exports, old.imports)
		}
		for _, r := range old.refs {
			got := parsed.Definition(f.uri, r.span.Start)
			want := recovery.Definition(f.uri, r.span.Start)
			if !slices.Equal(got, want) {
				t.Errorf("%s %v: got %v, want %v", path, r.span, got, want)
			}
		}
	}
	uri := protocol.FileURI(filepath.Join(root, "lib.ts"))
	at := protocol.Position{Character: 17}
	got := parsed.References(context.Background(), uri, at, true)
	want := recovery.References(context.Background(), uri, at, true)
	if len(want) < 6 || !slices.Equal(got, want) {
		t.Fatalf("references got %v, want %v", got, want)
	}
	if err := parsed.Update(uri, []byte("export function run(")); err != nil || !parsed.Partial(uri) || len(parsed.Problems(uri)) == 0 {
		t.Fatalf("unfinished syntax did not use recovery %v %v", err, parsed.Problems(uri))
	}
}

func TestECMATypeAndBindingScopes(t *testing.T) {
	idx := New()
	const src = "import * as api from './api'\ninterface Map { [api: string]: number }\nconst x: api.Item = api.make()\nfunction f({api}: {api:number}){return api}\nnamespace Nested { export const api = 7 }"
	const uri = "file:///src/main.ts"
	const other = "file:///src/api.ts"
	if err := idx.Update(other, []byte("export interface Item {}\nexport function make(){}")); err != nil {
		t.Fatal(err)
	}
	if err := idx.Update(uri, []byte(src)); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		at     protocol.Position
		target string
		line   uint32
	}{
		{protocol.Position{Line: 2, Character: 14}, other, 0},
		{protocol.Position{Line: 2, Character: 25}, other, 1},
		{protocol.Position{Line: 3, Character: 40}, uri, 3},
	} {
		got := idx.Definition(uri, test.at)
		if len(got) != 1 || got[0].URI != test.target || got[0].Range.Start.Line != test.line {
			t.Errorf("%+v got %+v", test, got)
		}
	}
}

func TestECMAHintKeysAreConservative(t *testing.T) {
	root := t.TempDir()
	path := func(name string) string { return filepath.Join(root, name) }
	for _, tc := range []struct{ spec, target string }{
		{"./a.js", "a.ts"}, {"./foo.bar", "foo.bar.d.ts"}, {"./component", "component/index.tsx"},
		{"./x.y/index", "x.y/index.mts"}, {"./.config.cjs", ".config.d.cts"}, {"./a/..", "index.js"},
		{"./", "index.ts"}, {"./dir/", "dir/index.js"}, {"./a/../mod.mjs", "mod.mts"},
	} {
		caller := path("use.ts")
		target := path(tc.target)
		hints := map[string][]string{}
		if !AddECMAHints(hints, caller, []byte("export {f} from '"+tc.spec+"'")) {
			t.Fatal(tc.spec)
		}
		idx := New(root)
		idx.SetManifest(func(p string) bool { return p == target })
		if got := idx.modulePath(&file{uri: protocol.FileURI(caller), dir: root, lang: "typescript"}, tc.spec, idx.knownModule); got != target {
			t.Fatalf("bad fixture %v: %q", tc, got)
		}
		if !slices.Contains(ECMACallers(hints, target), caller) {
			t.Errorf("missing %v in %v", tc, hints)
		}
	}
}
