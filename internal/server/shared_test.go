package server

import (
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/golang"
	"github.com/polymorphicat/one-lsp/internal/jvm"
	"github.com/polymorphicat/one-lsp/internal/lexical"
	"github.com/polymorphicat/one-lsp/internal/protocol"
)

// Check object identity, not just the total number of mapped paths. A and B
// must really use the same Y syntax after a simultaneous cold start.
func TestOverlappingWorkspaceLifetimes(t *testing.T) {
	root := t.TempDir()
	paths := func(project, name string) string { return filepath.Join(root, project, name) }
	for _, project := range []string{"X", "Y", "Z"} {
		if err := os.Mkdir(paths(project, ""), 0700); err != nil {
			t.Fatal(err)
		}
		for name, data := range map[string]string{
			"Demo.kt": "fun demo() = 1", "Java.java": "class Java {}", "main.go": "package demo\nfunc Run() {}",
			"demo.py": "def demo(): pass", "Demo.cs": "namespace Same; class Demo {}", "lib.js": "export const value = 1",
			"build.gradle.kts": "val demo = 2", "api.ts": "export const run = 1", "use.ts": "import {run} from './api'\nrun",
		} {
			if err := os.WriteFile(paths(project, name), []byte(data), 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	var p Pool
	newWindow := func() *workspace {
		w := &workspace{pool: &p, index: jvm.New(), goIndex: golang.New(), open: map[string]document{},
			languages: []string{"kotlin", "java", "go", "typescript", "python", "csharp", "javascript"}, syntax: lexical.New()}
		t.Cleanup(w.close)
		return w
	}
	a, b := newWindow(), newWindow()
	var wg sync.WaitGroup
	for w, projects := range map[*workspace][]string{a: {"X", "Y"}, b: {"Y", "Z"}} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for _, project := range projects {
				w.scan(fileURI(paths(project, "")))
				w.scan(fileURI(paths(project, "")))
			}
		}()
	}
	wg.Wait()
	names := []string{"Demo.kt", "Java.java", "build.gradle.kts", "main.go", "api.ts", "use.ts", "demo.py", "Demo.cs", "lib.js"}
	for _, n := range names {
		uri := fileURI(paths("Y", n))
		if p.files[sharedKey{uri, b.seen[uri]}].refs != 2 {
			t.Fatal("unexpected Y references", uri)
		}
		switch language(n) {
		case "lexical":
			if a.syntax.DiskFile(uri) != b.syntax.DiskFile(uri) {
				t.Fatal("duplicated lexical index", n)
			}
		case "go":
			if a.goIndex.DiskFile(uri) != b.goIndex.DiskFile(uri) {
				t.Fatal("duplicated Go index")
			}
		default:
			if a.index.DiskFile(uri) != b.index.DiskFile(uri) {
				t.Fatal("duplicated JVM index", n)
			}
		}
	}
	if len(p.files) != 3*len(names) || a.reused+b.reused != len(names) {
		t.Fatal(a.poolStatus(), b.poolStatus())
	}
	api := fileURI(paths("Y", "api.ts"))
	checkTS := func(w *workspace, line uint32) {
		t.Helper()
		defs := w.syntax.Definition(fileURI(paths("Y", "use.ts")), protocol.Position{Line: 1})
		if len(defs) != 1 || defs[0].URI != api || defs[0].Range.Start.Line != line {
			t.Fatalf("shared caller followed another window's target: %+v", defs)
		}
	}
	a.update(document{URI: api, Version: 1, Text: "\nexport const run = 2"})
	checkTS(a, 1)
	checkTS(b, 0)
	y := fileURI(paths("Y", "Demo.kt"))
	saved := b.index.DiskFile(y)
	a.close()
	a.close() // shutdown followed by EOF is idempotent
	checkTS(b, 0)
	if len(p.files) != 2*len(names) || saved != b.index.DiskFile(y) {
		t.Fatal("Y must remain installed", b.poolStatus())
	}
	for id, f := range p.files {
		if f.refs != 1 || !b.inScope(filePath(id.uri)) {
			t.Fatal("unowned record retained", id.uri)
		}
	}
	c := newWindow()
	c.scan(fileURI(paths("Y", "")))
	if err := os.WriteFile(paths("Y", "Demo.kt"), []byte("fun changed() = 3"), 0600); err != nil {
		t.Fatal(err)
	}
	c.reload(y)
	if len(p.files) != 2*len(names)+1 || saved != b.index.DiskFile(y) || saved == c.index.DiskFile(y) {
		t.Fatal("disk revisions must coexist")
	}
	b.reload(y)
	if len(p.files) != 2*len(names) || b.index.DiskFile(y) != c.index.DiskFile(y) {
		t.Fatal("stale version not dropped")
	}
	c.close()
	b.close()
	if len(p.files) != 0 {
		t.Fatal("retained", len(p.files))
	}
}
