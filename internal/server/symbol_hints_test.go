package server

import (
	"bytes"
	"context"
	"fmt"
	"strings"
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
	if m.symbolScans[symbolScan{word: "absent"}] {
		t.Fatal("saved incomplete search")
	}
	q.ctx = context.Background()
	q.workspaceSymbols("a.b")
	if m.loaded != len(m.files) || m.symbolHints != nil {
		t.Fatal("qualified query did not fall back")
	}
}

func TestCandidateIdentifierBoundaries(t *testing.T) {
	for _, test := range []struct {
		source, word string
		want         bool
	}{
		{"do_work_here = 2", "work", false},
		{"a1name name9 nameX", "name", false},
		{"UserAccount, account_name, account.name", "account", true},
		{"x = obj.go", "go", true},
		{"a_b_c", "_", false},
		{"_('ok')", "_", true},
		{"f'{local.func()}'", "func", true},
		{"# target", "target", true},
		{"'quoted'", "quoted", true},
		{"名x名", "x", true},
		{"取得()", "取得", true},
		{"", "not_here", false},
		{"", "", true},
	} {
		if got := containsIdentifier([]byte(test.source), []byte(test.word)); got != test.want {
			t.Errorf("%q in %q = %t", test.word, test.source, got)
		}
	}
}

func TestPythonPendingScansAreScopedAndRetryIncompleteReads(t *testing.T) {
	m := newManifest(onDemand)
	files := map[string]string{"a/call.py": "unused_process()", "b/call.py": "process()", "b/empty.py": "pass"}
	for name := range files {
		m.discover(name)
	}
	reads := 0
	q := loadQuery{manifest: m, progress: func(string, int, int) {},
		peek: func(name string) ([]byte, error) { reads++; return []byte(files[name]), nil },
		read: func(name string) { m.mark(name, protocol.Parsed) }}
	search := func(root string) {
		q.callerCandidates(symbolScan{scope: root + "/api.py", word: "process"}, func(p string) bool {
			return strings.HasPrefix(p, root+"/")
		}, containsIdentifier)
	}
	search("a")
	search("a")
	if reads != 1 || m.loaded != 0 {
		t.Fatalf("skipped caller should stay pending, loaded %d in %d reads", m.loaded, reads)
	}
	search("b")
	if m.loaded != 1 || q.pending("b/call.py") {
		t.Fatal("a negative in another root masked the caller")
	}
	for i := 0; i < 40; i++ {
		m.discover(fmt.Sprintf("c/idle%d.py", i))
	}
	q.workspaceSymbols("process")
	if q.pending("a/call.py") {
		t.Fatal("an identifier miss masked a workspace substring")
	}
	files["b/empty.py"] = "process()"
	m.discover("b/empty.py")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	q.ctx = ctx
	search("b")
	if len(m.symbolScans) != 0 {
		t.Fatal("cached cancelled search")
	}
	q.ctx = context.Background()
	q.read = func(path string) { m.mark(path, protocol.Failed) }
	search("b")
	if m.failed != 1 || len(m.symbolScans) != 0 {
		t.Fatal("cached failed read")
	}
	q.read = func(path string) { m.mark(path, protocol.Parsed) }
	search("b")
	if m.failed != 0 || q.pending("b/empty.py") {
		t.Fatal("missed caller after failed read")
	}
}

func TestSearchBareAndSyntheticOutlineNames(t *testing.T) {
	files := map[string]string{
		"one.zig":  "pub const Widget = struct { pub fn Get() void {} };",
		"one.lua":  "local function say() end",
		"one.dart": "class Record { Record(); }",
		"one.rs":   "macro_rules! Alert { () => {} }",
	}
	m := newManifest(onDemand)
	for i := range 72 {
		files[fmt.Sprintf("unrelated%d.ts", i)] = "export let x = 1"
	}
	for p := range files {
		m.discover(p)
	}
	q := loadQuery{manifest: m, progress: func(string, int, int) {},
		peek: func(p string) ([]byte, error) { return []byte(files[p]), nil },
		read: func(p string) { m.mark(p, protocol.Parsed) }}
	for i, check := range []struct{ word, path string }{
		{"AlErT", "one.rs"}, {"gEt", "one.zig"}, {"AY", "one.lua"}, {"NEW", "one.dart"},
	} {
		q.workspaceSymbols(check.word)
		if q.pending(check.path) || m.loaded != i+1 {
			t.Fatalf("%s loaded %d, expected %s", check.word, m.loaded, check.path)
		}
	}
	q.workspaceSymbols("x")
	if m.loaded != len(files) {
		t.Fatal("one-byte search omitted pending results")
	}
}
