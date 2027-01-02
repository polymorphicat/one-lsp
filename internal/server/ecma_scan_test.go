package server

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/lexical"
	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func TestECMAScanIndependentReaders(t *testing.T) {
	root := t.TempDir()
	path := func(name string) string { return filepath.Join(root, name) }
	m := newManifest(onDemand)
	for i := range 300 {
		m.discover(path(fmt.Sprintf("caller%d.ts", i)))
	}
	for _, name := range []string{"overlay.ts", "other.go", "../outside.ts", "broken.js", "retry.ts"} {
		m.discover(path(name))
	}
	m.mark(path("overlay.ts"), protocol.Parsed)
	m.mark(path("retry.ts"), protocol.Failed)
	related := lexical.New(root).RelatedFiles(path("api.ts"))

	// Each reader reuses a single buffer, just like a live candidate reader.
	readers := 0
	reader := func() func(string) ([]byte, error) {
		readers++
		var buf []byte
		return func(p string) ([]byte, error) {
			switch p {
			case path("broken.js"):
				return []byte("export * from './unclosed"), nil
			case path("retry.ts"):
				return nil, os.ErrInvalid
			}
			buf = append(buf[:0], "import './api.js'; import './api'; export * from '../pkg/index';"...)
			return buf, nil
		}
	}
	var want map[string][]string
	for _, parallel := range []bool{false, true} {
		q := loadQuery{manifest: m, ctx: t.Context(), peek: reader()}
		readers = 0
		if parallel {
			q.newPeek = reader
		}
		var progress []int
		q.progress = func(phase string, done, total int) {
			if phase == "loading" && total == len(m.files) {
				progress = append(progress, done)
			}
		}
		var loaded []string
		q.read = func(p string) { loaded = append(loaded, p) }
		hints := make(map[string][]string)
		q.loadFiles(q.scanECMAHints(related, hints))
		if !slices.Equal(progress, []int{0, 64, 128, 192, 256}) || !slices.Equal(loaded, []string{path("broken.js"), path("retry.ts")}) {
			t.Fatalf("parallel=%v progress=%v fallback=%v", parallel, progress, loaded)
		}
		if n := min(4, runtime.GOMAXPROCS(0)); parallel && n > 1 && readers != n {
			t.Fatalf("expected %d independent readers, got %d", n, readers)
		}
		for _, paths := range hints {
			slices.Sort(paths)
		}
		if len(hints["api"]) != 300 || len(hints["index"]) != 300 {
			t.Fatalf("unexpected caller counts %d and %d", len(hints["api"]), len(hints["index"]))
		}
		if !parallel {
			want = hints
		} else if !reflect.DeepEqual(hints, want) {
			t.Fatal("parallel scan changed import hints")
		}
	}
}

func TestECMAScanCancellation(t *testing.T) {
	m := newManifest(onDemand)
	for i := range 300 {
		m.discover(fmt.Sprintf("caller%d.ts", i))
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	reader := func() func(string) ([]byte, error) {
		return func(string) ([]byte, error) { return nil, os.ErrInvalid }
	}
	q := loadQuery{manifest: m, ctx: ctx, peek: reader(), newPeek: reader}
	q.progress = func(_ string, done, _ int) {
		if done == 64 {
			cancel()
		}
	}
	fallback := q.scanECMAHints(func(string) bool { return true }, make(map[string][]string))
	if !q.cancelled() || fallback != nil {
		t.Fatalf("cancelled=%v fallback=%v", q.cancelled(), fallback)
	}
}
