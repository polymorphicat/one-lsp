package server

import (
	"bytes"
	"context"
	"fmt"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func TestSymbolFilterNeverSkipsSubstrings(t *testing.T) {
	var scratch []byte
	for _, text := range []string{"package client\nfunc RunClient() {}", "interface Kernel { hello(): string }", "定義 xYZservice", "abc1234ä", "x_\xffQwse"} {
		raw := []byte(text)
		scratch = foldedSource(scratch[:0], raw)
		if !bytes.Equal(scratch, bytes.ToLower(raw)) || string(raw) != text {
			t.Fatal(text, scratch)
		}
		var h symbolHint
		h.add(scratch)
		for i := 0; i < len(scratch); i++ {
			for j := i; j <= len(scratch); j++ {
				if !h.mayContain(scratch[i:j]) {
					t.Fatal("lost substring", string(scratch[i:j]))
				}
			}
		}
	}
}

func TestSearchPendingSymbolsInvalidation(t *testing.T) {
	m := newManifest(onDemand)
	pending := map[string]string{"one.ts": "export function Needle(){}", "one.go": "package Kernel", "generated.kt": "class Controller", "escape.js": `export function \u0063all(){}`}
	for i := 0; i < 80; i++ {
		pending[fmt.Sprintf("file%d.py", i)] = "class Idle: pass"
	}
	for path := range pending {
		m.discover(path)
	}
	reads := 0
	q := loadQuery{manifest: m, progress: func(string, int, int) {}, peek: func(p string) ([]byte, error) { reads++; return []byte(pending[p]), nil }, read: func(p string) { m.mark(p, protocol.Parsed) }}
	q.workspaceSymbols("NeedLe")
	if m.loaded != 3 || q.pending("one.ts") || q.pending("escape.js") || q.pending("generated.kt") {
		t.Fatal("wrong eager set", m.loaded)
	}
	first := reads
	q.workspaceSymbols("needle")
	if reads != first {
		t.Fatal("rescanned", reads)
	}
	q.workspaceSymbols("kernel")
	if q.pending("one.go") || reads > first+1 {
		t.Fatalf("lost Unicode or ignored filter: %d -> %d", first, reads)
	}
	pending["file2.py"] = "class Needle: pass"
	m.discover("file2.py")
	q.workspaceSymbols("needle")
	if q.pending("file2.py") || m.symbolHints["file2.py"] != nil {
		t.Fatal("stale watcher hint")
	}
	m.mark("file3.py", protocol.Failed)
	pending["file3.py"] = "def needle(): pass"
	q.workspaceSymbols("needle")
	if q.pending("file3.py") || m.failed != 0 {
		t.Fatal("failed read not retried")
	}
	m.forget("file4.py")
	if m.symbolHints["file4.py"] != nil {
		t.Fatal("retained deleted file")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	q.ctx = ctx
	q.workspaceSymbols("absent")
	if m.symbolScans["absent"] {
		t.Fatal("saved incomplete search")
	}
	q.ctx = context.Background()
	q.workspaceSymbols("a.b")
	if m.loaded != len(m.files) || m.symbolHints != nil {
		t.Fatal("qualified query did not fall back")
	}
}
