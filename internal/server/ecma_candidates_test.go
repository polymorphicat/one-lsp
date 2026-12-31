package server

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/lexical"
	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func TestECMASwitchTargetsReusesHintsButRechecksPriority(t *testing.T) {
	root := t.TempDir()
	path := func(rel string) string { return filepath.Join(root, rel) }
	files := map[string]string{
		path("a.ts"):               "export function run() {}",
		path("b/index.ts"):         "export function run() {}",
		path("one.ts"):             "import {run} from './a.js'; run()",
		path("two.ts"):             "import {run} from './b'; run()",
		path("other/a.ts"):         "export function run() {}",
		path("other/lookalike.ts"): "import {run} from './a.js'; run()",
	}
	for i := 0; i < 40; i++ {
		files[path(fmt.Sprintf("unused%d.ts", i))] = "const x=0"
	}
	m := newManifest(onDemand)
	for p := range files {
		m.discover(p)
	}
	idx := lexical.New(root)
	idx.SetManifest(m.known)
	var scans int
	q := loadQuery{manifest: m, syntax: idx, ctx: context.Background(), progress: func(string, int, int) {},
		peek: func(p string) ([]byte, error) {
			if p == path("unused0.ts") {
				scans++
			}
			return []byte(files[p]), nil
		},
		read: func(p string) {
			if err := idx.Update(fileURI(p), []byte(files[p])); err != nil {
				t.Fatal(err)
			}
			m.mark(p, protocol.Parsed)
		},
	}
	at := protocol.Position{Character: 17}
	for _, target := range []string{"a.ts", "b/index.ts", "a.ts"} {
		p := path(target)
		if !q.selectCallers(p, at) {
			t.Fatal(target)
		}
		if got := idx.References(q.ctx, fileURI(p), at, true); len(got) != 3 {
			t.Fatalf("%s: %+v", target, got)
		}
	}
	if scans != 1 || m.loaded != 4 || !q.pending(path("other/lookalike.ts")) {
		t.Fatalf("scans=%d loaded=%d", scans, m.loaded)
	}
}
