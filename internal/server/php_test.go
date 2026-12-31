package server

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/lexical"
	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func TestPHPOnDemandInputs(t *testing.T) {
	root := t.TempDir()
	entry := filepath.Join(root, "Entry.php")
	api := filepath.Join(root, "Lib.php")
	include := filepath.Join(root, "util.php")
	files := map[string]string{
		entry:   `<?php declare(strict_types=1); require_once "util.php"; use Store\Item as Product; function pay(Product $p) { $p->sell("bad"); } print_id("bad");`,
		api:     `<?php namespace Store; class Item { public function sell(int $id) {} }`,
		include: `<?php function print_id(int $id) {}`,
	}
	for i := range 40 {
		files[filepath.Join(root, fmt.Sprintf("Other%d.php", i))] = `<?php class Other {}`
	}
	q := loadQuery{manifest: newManifest(onDemand), syntax: lexical.New(root), ctx: t.Context(), progress: func(string, int, int) {}}
	for path := range files {
		q.discover(path)
	}
	q.peek = func(p string) ([]byte, error) { return []byte(files[p]), nil }
	q.read = func(p string) {
		if err := q.syntax.Update(fileURI(p), []byte(files[p])); err != nil {
			t.Fatal(err)
		}
		q.mark(p, protocol.Parsed)
	}
	at := protocol.Position{Character: uint32(strings.Index(files[entry], "sell("))}
	q.diagnosticInputs(entry, at)
	uri := fileURI(entry)
	if got := q.syntax.PHPTypeProblems(t.Context(), uri); len(got) != 2 || q.loaded != 3 {
		t.Fatalf("cold diagnostics %v, parsed %d", got, q.loaded)
	}
	if got := q.syntax.Definition(uri, at); len(got) != 1 || got[0].URI != fileURI(api) {
		t.Fatalf("method definition %v", got)
	}
	files[entry] = strings.ReplaceAll(files[entry], `"bad"`, "1")
	q.read(entry)
	q.diagnosticInputs(entry, at)
	if got := q.syntax.PHPTypeProblems(t.Context(), uri); len(got) != 0 || q.loaded != 3 {
		t.Fatalf("edited diagnostics %v, parsed %d", got, q.loaded)
	}
}

func TestPHPNamespaceCompletionDemand(t *testing.T) {
	for _, tt := range []struct{ expr, label string }{
		{"$copy->ti", "title"},
		{"Helper::sca", "scale"},
	} {
		t.Run(tt.label, func(t *testing.T) {
			root := t.TempDir()
			entry := filepath.Join(root, "Main.php")
			code := `<?php use Library\Helper; function read(Helper $item){ $copy = $item; ` + tt.expr + `; }`
			files := map[string]string{
				entry:                              code,
				filepath.Join(root, "Methods.php"): `<?php namespace Library; class Helper {public function title() {} public static function scale() {}}`,
			}
			for i := range 36 {
				files[filepath.Join(root, fmt.Sprintf("Other%d.php", i))] = "<?php class Skipped {}"
			}
			q := loadQuery{manifest: newManifest(onDemand), syntax: lexical.New(root), ctx: t.Context(), progress: func(string, int, int) {}}
			for p := range files {
				q.discover(p)
			}
			q.peek = func(p string) ([]byte, error) { return []byte(files[p]), nil }
			q.read = func(p string) {
				if err := q.syntax.Update(fileURI(p), []byte(files[p])); err != nil {
					t.Fatal(err)
				}
				q.mark(p, protocol.Parsed)
			}
			q.load(entry)
			at := protocol.Position{Character: uint32(strings.Index(code, tt.expr) + len(tt.expr))}
			q.completeNamespace(entry, code, at)
			items := q.syntax.Complete(fileURI(entry), code, at)
			if len(items) != 1 || items[0].Label != tt.label || q.loaded != 2 {
				t.Fatalf("got %v after parsing %d files, owner %q", items, q.loaded, q.syntax.CompletionOwner(entry, code, at))
			}
		})
	}
}

func TestPHPCompletionDemandChain(t *testing.T) {
	root := t.TempDir()
	entry := filepath.Join(root, "Entry.php")
	model := filepath.Join(root, "Records.php")
	data := filepath.Join(root, "Data.php")
	code := `<?php use Lib\Repository as Store; function f(Store $s){ $s->latest()?->ti; }`
	files := map[string]string{
		entry: code,
		model: `<?php namespace Lib; class Repository { public function latest(): ?Record {} }`,
		data:  `<?php namespace Lib; class Record { public string $title; }`,
	}
	for i := range 45 {
		files[filepath.Join(root, fmt.Sprintf("Other%d.php", i))] = `<?php namespace Lib; class Other { public function f(Repository $r): Record {} }`
	}
	q := loadQuery{manifest: newManifest(onDemand), syntax: lexical.New(root), ctx: t.Context(), progress: func(string, int, int) {}}
	for path := range files {
		q.discover(path)
	}
	peeks, reads := 0, 0
	q.peek = func(path string) ([]byte, error) { peeks++; return []byte(files[path]), nil }
	q.read = func(path string) {
		reads++
		if err := q.syntax.Update(fileURI(path), []byte(files[path])); err != nil {
			t.Fatal(err)
		}
		q.mark(path, protocol.Parsed)
	}
	q.load(entry)
	at := protocol.Position{Character: uint32(strings.Index(code, "->ti;") + 4)}
	check := func(want string) {
		t.Helper()
		items := q.completeNamespace(entry, code, at)
		if len(items) != 1 || items[0].Label != want || reads != 3 || peeks != len(files)-1 {
			t.Fatalf("got %v, reads=%d peeks=%d", items, reads, peeks)
		}
	}
	check("title")
	// An open, edited dependency supersedes the still-unchanged disk file.
	if err := q.syntax.Update(fileURI(data), []byte(strings.Replace(files[data], "title", "time", 1))); err != nil {
		t.Fatal(err)
	}
	q.mark(data, protocol.Parsed)
	check("time")
}
