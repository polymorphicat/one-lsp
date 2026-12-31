package server

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/golang"
	"github.com/polymorphicat/one-lsp/internal/jvm"
	"github.com/polymorphicat/one-lsp/internal/lexical"
	"github.com/polymorphicat/one-lsp/internal/protocol"
)

// A lost lease is a deterministic failure. The post-GC samples also catch
// larger retained allocations outside the pool. Test RSS separately in a
// real server, where neither the race detector nor other tests affect it.
func TestNavigationMemory(t *testing.T) {
	root := t.TempDir()
	sources := map[string]string{
		"api.go":         "func Run%d() int {return 1}\n",
		"api.js":         "export function run%d() { return 42 }\n",
		"api.py":         "def run%d(): return 42\n",
		"api.h":          "int run%d(void);\n",
		"api.hpp":        "namespace api { int run%d() {return 42;} }\n",
		"api.rs":         "pub fn run%d() -> i32 { 42 }\n",
		"api.cs":         "class Tool%d { public static int Run() => 42; }\n",
		"api.php":        "function run%d() {return 42;}\n",
		"api.sh":         "run%d() { echo 42; }\n",
		"Types.scala":    "case class Item%d(value: Int)\n",
		"Api.java":       "class Thing%d {}\n",
		"Extra.kt":       "class Other%d\n",
		"build.sbt":      "lazy val module%d = project\n",
		"build.gradle":   "tasks.register('job%d')\n",
		"CMakeLists.txt": "set(VALUE%d 1)\n",
		"api.ts":         "export function run%d(): number { return 42 }\n",
	}
	write := func(name, src string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, name), []byte(src), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for name, pattern := range sources {
		var b strings.Builder
		if name == "api.go" {
			b.WriteString("package demo\n")
		}
		if name == "api.php" {
			b.WriteString("<?php\n")
		}
		for i := range 80 {
			fmt.Fprintf(&b, pattern, i)
		}
		write(name, b.String())
	}
	write("go.mod", "module example.org/demo\ngo 1.24\n")
	write("main.py", "from api import run0\nrun0()")
	var pool Pool
	connect := func() *workspace {
		w := &workspace{pool: &pool, index: jvm.New(), goIndex: golang.New(), syntax: lexical.New(), open: map[string]document{},
			languages: []string{"go", "javascript", "python", "c", "cpp", "rust", "csharp", "php", "shellscript", "typescript", "scala", "java", "kotlin"}}
		w.scan(fileURI(root))
		return w
	}
	caller, def := fileURI(filepath.Join(root, "main.py")), fileURI(filepath.Join(root, "api.py"))
	check := func(w *workspace, line uint32) {
		t.Helper()
		hits := w.syntax.Definition(caller, protocol.Position{Line: 1})
		if len(hits) != 1 || hits[0].URI != def || hits[0].Range.Start.Line != line {
			t.Fatalf("wrong definition: %+v", hits)
		}
	}
	cycle := func() {
		a, b := connect(), connect()
		if len(pool.files) != len(sources)+1 || b.reused != len(sources)+1 {
			t.Fatal("missing shared files", b.poolStatus())
		}
		goURI := fileURI(filepath.Join(root, "api.go"))
		for version := 1; version <= 8; version++ {
			a.update(document{URI: goURI, Version: version, Text: fmt.Sprintf("package demo\nvar X int = %q", fmt.Sprint(version))})
			if _, items := a.goIndex.Diagnostics(goURI); len(items) != 1 {
				t.Fatal("lost Go diagnostic", items)
			}
			if _, items := b.goIndex.Diagnostics(goURI); len(items) != 0 {
				t.Fatal("cross-session diagnostic", items)
			}
			a.update(document{URI: def, Version: version, Text: strings.Repeat("\n", version) + "def run0(): return 7\n#" + strings.Repeat("x", 32768)})
			check(a, uint32(version))
			check(b, 0)
		}
		if edits, err := b.goIndex.Rename(context.Background(), goURI, protocol.Position{Line: 1, Character: 6}, "Another"); err != nil || len(edits[goURI]) != 1 {
			t.Fatal("rename preview", err)
		}
		scala := fileURI(filepath.Join(root, "Types.scala"))
		a.update(document{URI: scala, Version: 1, Text: "case class Local(value: Int)"})
		if len(a.index.Symbols(scala, "Item")) != 0 || len(b.index.Symbols(scala, "Item")) != 160 {
			t.Fatal("shared Scala overlay")
		}
		a.close()
		check(b, 0)
		for _, scan := range pool.files {
			if scan.refs != 1 {
				t.Fatalf("unreleased lease: %d", scan.refs)
			}
		}
		b.close()
		if len(pool.files) != 0 || a.goIndex != nil || b.goIndex != nil || a.index != nil || b.index != nil || a.syntax != nil || b.syntax != nil || a.open != nil || b.open != nil {
			t.Fatal("index retained after both sessions closed")
		}
	}
	sample := func() uint64 {
		runtime.GC()
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		return m.HeapAlloc
	}
	for range 4 {
		cycle()
	}
	base := sample()
	rounds := 24
	if os.Getenv("ONE_LSP_TEST_MEMORY") == "1" {
		rounds = 128
	}
	for range rounds {
		cycle()
	}
	end := sample()
	t.Logf("%d cycles, post-GC heap %d -> %d bytes, delta %+d", rounds, base, end, int64(end)-int64(base))
	if end > base+(8<<20) {
		t.Fatal("post-GC heap grew by more than 8 MiB")
	}
}
