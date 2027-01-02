package server

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"sync/atomic"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func TestTSCallerReadsScope(t *testing.T) {
	root := t.TempDir()
	write := tsGraphWriter(t, root)
	if err := os.Mkdir(filepath.Join(root, "nested"), 0700); err != nil {
		t.Fatal(err)
	}
	write("tsconfig.json", "{}")
	write("nested/tsconfig.json", "{}")
	nested := filePath(write("nested/other.ts", "api.keep()"))
	const source = "export class API { keep() {} }"
	model := filePath(write("model.ts", source))
	changed := write("changed.ts", "api.keep()")
	opened := write("opened.ts", "api.drop()")
	loaded := filePath(write("loaded.ts", "api.drop()"))
	write("obvious.js", "api.keep()")
	write("decl.ts", "class A {keep() {}}")
	write("quoted.ts", "api['keep']()")
	write("note.ts", "// keep")
	for i := range tsCallerReadBatch {
		write(fmt.Sprintf("f%d.ts", i), "api.$keep(); api.keep$(); api.保留()")
	}
	s := tsSession(t, root, "typescript", "javascript")
	s.ctx = t.Context()
	// An indexed file changed on disk without a corresponding watcher edit.
	s.remember(changed, fileKey(filePath(changed), []byte("api.drop()")))
	s.open[opened] = document{URI: opened, Text: "unsaved.keep()"}
	v := s.typeView()
	in, reason := v.tsInput(model, false, source)
	if in == nil || in.config == "" {
		t.Fatalf("missing configured graph: %s", reason)
	}
	in.loaded[filepath.ToSlash(loaded)] = "saved.keep()"
	for _, tc := range []struct {
		word           string
		implementation bool
		count          int
	}{
		{"keep", false, 5}, {"keep", true, 2}, {"保留", false, tsCallerReadBatch},
	} {
		var want []tsCaller
		for _, parallel := range []bool{false, true} {
			view := v
			if !parallel {
				view.projectReader = nil
			}
			s.manifest.tsWords = nil
			got := view.tsCallerCandidates(in, filepath.ToSlash(model), tc.word, tc.implementation)
			if len(got) != tc.count || parallel && !slices.Equal(want, got) {
				t.Fatalf("parallel=%t %v: candidates %+v, serial %+v", parallel, tc, got, want)
			}
			want = got
			h := s.manifest.tsWords
			if h[nested] != nil || h[filePath(changed)] != nil || !h[filePath(opened)].matches([]byte("unsaved.keep()")) || !h[loaded].matches([]byte("saved.keep()")) {
				t.Fatal("scope, version check, or source precedence changed")
			}
		}
	}
	p := filePath(opened)
	s.manifest.markSource(p, protocol.Parsed, []byte("unsaved.keep()"))
	if s.manifest.tsWords[p] == nil {
		t.Fatal("lost exact first-parse hint")
	}
	s.manifest.markSource(p, protocol.Parsed, []byte("unsaved.drop()"))
	if s.manifest.tsWords[p] != nil {
		t.Fatal("retained stale hint")
	}
}

func callerReadFixture(t *testing.T) (typeView, *tsInput, string) {
	t.Helper()
	root := t.TempDir()
	m := newManifest(onDemand)
	model := filepath.Join(root, "api.ts")
	m.discover(model)
	for i := range 300 {
		m.discover(filepath.Join(root, fmt.Sprintf("f%03d.ts", i)))
	}
	v := typeView{ctx: t.Context(), manifest: m, roots: []string{root}, hasConfig: func(string) bool { return false }}
	in, reason := v.tsInput(model, false, "export class API { keep() {} }")
	if in == nil {
		t.Fatal(reason)
	}
	return v, in, filepath.ToSlash(model)
}

func TestTSCallerReadsBatches(t *testing.T) {
	v, in, target := callerReadFixture(t)
	var active, reads atomic.Int32
	readers, turns := 0, 0
	content := func(path string) string { return "api.keep(); // " + filepath.Base(path) }
	v.read = func(path string) []byte { reads.Add(1); return []byte(content(path)) }
	v.projectReader = func() tsProjectReader {
		readers++
		var buf []byte
		var busy atomic.Bool
		return func(f *tsProjectInput, verify bool) []byte {
			if verify || busy.Swap(true) {
				t.Error("shared scratch or wrong reader mode")
			}
			defer busy.Store(false)
			active.Add(1)
			defer active.Add(-1)
			reads.Add(1)
			buf = append(buf[:0], content(f.path)...)
			return buf
		}
	}
	v.betweenBatches = func() {
		turns++
		if active.Load() != 0 {
			t.Fatal("yielded with readers in flight")
		}
		if turns == 2 {
			// A definition may synchronously consult the same workspace.
			if n := len(v.manifest.tsWords); n < 127 || n > 128 {
				t.Fatalf("expected first batch to be visible, got %d", n)
			}
			nested := v
			nested.betweenBatches = nil
			nested.projectReader = nil
			nested.read = func(path string) []byte { return []byte(content(path)) }
			if len(nested.tsCallerCandidates(in, target, "keep", false)) != 300 {
				t.Fatal("reentrant scan")
			}
		}
	}
	got := v.tsCallerCandidates(in, target, "keep", false)
	if len(got) != 300 || turns != 3 || reads.Load() != 300 || active.Load() != 0 {
		t.Fatalf("got=%d turns=%d reads=%d active=%d", len(got), turns, reads.Load(), active.Load())
	}
	if n := min(4, runtime.GOMAXPROCS(0)); n > 1 && readers != n {
		t.Fatalf("created %d readers, want %d", readers, n)
	}
	for i, entry := range got {
		p := filepath.FromSlash(entry.name)
		if i > 0 && got[i-1].name >= entry.name || !v.manifest.tsWords[p].matches([]byte(content(p))) {
			t.Fatalf("bad order or borrowed scratch retained for %s", entry.name)
		}
	}
}

func TestTSCallerReadsCancel(t *testing.T) {
	v, in, target := callerReadFixture(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	in.ctx = ctx
	var active, reads atomic.Int32
	read := func(string) []byte {
		active.Add(1)
		defer active.Add(-1)
		reads.Add(1)
		cancel()
		return []byte("api.keep()")
	}
	v.read = read
	v.projectReader = func() tsProjectReader { return func(f *tsProjectInput, _ bool) []byte { return read(f.path) } }
	if got := v.tsCallerCandidates(in, target, "keep", false); got != nil || active.Load() != 0 || reads.Load() < 1 || reads.Load() > 4 {
		t.Fatalf("cancelled=%v reads=%d active=%d", got, reads.Load(), active.Load())
	}
	if runtime.GOMAXPROCS(0) > 1 && len(v.manifest.tsWords) != 0 {
		t.Fatal("cancelled batch published hints")
	}
}

func TestTSCallerReadsBudget(t *testing.T) {
	v, in, _ := callerReadFixture(t)
	m := v.manifest
	m.symbolHints = make(map[string]*symbolHint, maxSymbolHints-2)
	for i := range maxSymbolHints - 2 {
		m.symbolHints[strconv.Itoa(i)] = nil
	}
	var b tsCallerReads
	for i := range 16 {
		name := fmt.Sprintf("candidate%d.ts", i)
		b.files = append(b.files, tsCallerRead{input: tsProjectInput{name: name, path: name}, wantHint: true})
	}
	v.projectReader = func() tsProjectReader {
		return func(f *tsProjectInput, _ bool) []byte {
			if f.path == "candidate0.ts" {
				return nil
			}
			return []byte("api.keep()")
		}
	}
	got := b.flush(&v, in, func(string, bool, []byte) bool { return true }, nil)
	if len(got) != 15 || len(m.tsWords) != 2 || m.tsWords["candidate1.ts"] == nil || m.tsWords["candidate2.ts"] == nil {
		t.Fatalf("matches=%d stored=%v", len(got), m.tsWords)
	}
}
