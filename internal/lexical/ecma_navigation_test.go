package lexical

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func TestECMAHintsUseManifestAndRoot(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "src")
	nested := filepath.Join(src, "nested")
	idx := New(root, nested)
	known := map[string]bool{}
	for _, name := range []string{"tool.ts", "tool.js", "lib/index.ts", "nested/api.ts"} {
		known[filepath.Join(src, name)] = true
	}
	idx.SetManifest(func(p string) bool { return known[p] })
	for _, tt := range []struct{ file, code, want string }{
		{"use.ts", "import {fn} from './tool.js'", "tool.ts"},
		{"use.js", "const fn = require('./tool.js')", "tool.js"},
		{"view/index.tsx", "export {fn as renamed} from '../lib'", "lib/index.ts"},
		{"use.mts", "import api from './nested/api'", ""},
	} {
		deps, ok := idx.ECMAImportHints(filepath.Join(src, tt.file), []byte(tt.code))
		var want []string
		if tt.want != "" {
			want = []string{filepath.Join(src, tt.want)}
		}
		if !ok || !slices.Equal(deps, want) {
			t.Errorf("%s: %v %v", tt.code, deps, ok)
		}
	}
	for _, code := range []string{"import './broken", "import './multi\nline'", "import './a\\b'"} {
		if _, ok := idx.ECMAImportHints(filepath.Join(src, "use.ts"), []byte(code)); ok {
			t.Errorf("missing fallback: %q", code)
		}
	}
}

func TestECMASelectionDoesNotDependOnLoadOrder(t *testing.T) {
	root := t.TempDir()
	path := func(name string) string { return filepath.Join(root, name) }
	idx := New(root)
	files := map[string]string{
		path("lib.ts"): "export function fn(){}",
		path("lib.js"): "export function fn(){}",
		path("use.ts"): "import {fn} from './lib.js';\nfn();",
	}
	idx.SetManifest(func(path string) bool { _, ok := files[path]; return ok })
	load := func(p string) {
		if err := idx.Update(protocol.FileURI(p), []byte(files[p])); err != nil {
			t.Fatal(err)
		}
	}
	load(path("lib.js"))
	load(path("use.ts"))
	at := protocol.Position{Line: 1, Character: 1}
	if hits := idx.Definition(protocol.FileURI(path("use.ts")), at); len(hits) > 0 {
		t.Fatal("bound to lower-priority JS file", hits)
	}
	if loc := idx.FollowImport(path("use.ts"), at, load); loc.URI != protocol.FileURI(path("lib.ts")) {
		t.Fatal(loc)
	}
}
