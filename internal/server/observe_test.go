package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/polymorphicat/one-lsp/internal/golang"
	"github.com/polymorphicat/one-lsp/internal/jvm"
	"github.com/polymorphicat/one-lsp/internal/lexical"
	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func TestMemoryWindow(t *testing.T) {
	m := &MemoryMonitor{Pool: &Pool{}}
	if m.begin("textDocument/definition") != nil {
		t.Fatal("disabled sampler touched requests")
	}
	one := m.Read()
	if one.Enabled || one.Current.GoObjects == 0 || one.Current.RSS == 0 && residentBytes() != 0 || one.Current.Scans != nil || one.Peak != nil {
		t.Fatal(one)
	}
	m.Start()
	defer m.Stop()
	w := m.window.Load()
	first := m.begin("textDocument/references")
	untrusted := m.begin("private/file:///secret")
	next := m.Start()
	if m.window.Load() != w || next.Samples < 2 || next.Current.Active["references"] != 1 || next.Current.Active["other"] != 1 {
		t.Fatal(next)
	}
	if next.Current.RSS != 0 && (next.ActivePeak == nil || next.ActivePeak.Active["references"] != 1) {
		t.Fatal("missing active peak", next)
	}
	body, err := json.Marshal(next)
	if err != nil || strings.Contains(string(body), "secret") {
		t.Fatal("request leaked into report", err)
	}
	untrusted.Add(-1)
	last := m.Stop()
	select {
	case <-w.done:
	default:
		t.Fatal("sampler still running")
	}
	if last.Enabled || last.Samples <= next.Samples || m.Pool.memory != nil || m.Read().Peak != nil || m.begin("initialize") != nil {
		t.Fatal(last)
	}
	if start := m.Start(); start.Samples != 1 || len(start.Current.Active) > 0 {
		t.Fatal(start)
	}
	first.Add(-1) // a late completion from the old window
	if len(m.Read().Current.Active) != 0 {
		t.Fatal("active request escaped its window")
	}
}

func memoryWorkspace(pool *Pool) *workspace {
	return &workspace{pool: pool, index: jvm.New(), goIndex: golang.New(), syntax: lexical.New(),
		languages: []string{"go", "java", "typescript"}, open: map[string]document{}}
}

func writeMemoryFiles(t testing.TB) string {
	t.Helper()
	root := t.TempDir()
	for name, source := range map[string]string{
		"Demo.java": "class Demo {}",
		"demo.go":   "package demo\nfunc Demo(){}",
		"demo.ts":   "export function demo() {}",
	} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(source), 0600); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func TestMemoryDeduplicatesOnlyEqualVersions(t *testing.T) {
	root := writeMemoryFiles(t)
	m := &MemoryMonitor{Pool: &Pool{}}
	open := func() *workspace {
		w := memoryWorkspace(m.Pool)
		t.Cleanup(w.close)
		w.scan(fileURI(root))
		return w
	}
	a, b := open(), open()
	got := m.Start().Current.Scans // enable with existing leases
	defer m.Stop()
	if got.Go.Files != 1 || got.JVM.Files != 1 || got.Lexical.Files != 1 || got.MultiSession.Files != 3 ||
		got.MultiSession.Bytes != got.Go.Bytes+got.JVM.Bytes+got.Lexical.Bytes || got.Go.Bytes == 0 || got.JVM.Bytes == 0 || got.Lexical.Bytes == 0 {
		t.Fatal(got)
	}
	c := open()
	if *m.Read().Current.Scans != *got {
		t.Fatal("third lease counted again")
	}
	c.close()
	if *m.Read().Current.Scans != *got {
		t.Fatal("third lease prematurely released")
	}
	name := filepath.Join(root, "demo.ts")
	if err := os.WriteFile(name, []byte("export const x = 1"), 0600); err != nil {
		t.Fatal(err)
	}
	b.reload(fileURI(name))
	if diff := m.Read().Current.Scans; diff.Lexical.Files != 2 || diff.MultiSession.Files != 2 || diff.MultiSession.Bytes != got.Go.Bytes+got.JVM.Bytes {
		t.Fatal(diff)
	}
	a.close()
	if rest := m.Read().Current.Scans; rest.Lexical.Files != 1 || rest.MultiSession.Files != 0 || rest.MultiSession.Bytes != 0 {
		t.Fatal(rest)
	}
	b.close()
	if empty := m.Read().Current.Scans; *empty != (ScanMemory{}) {
		t.Fatal(empty)
	}
}

func TestMemoryConcurrentLeasesAndToggles(t *testing.T) {
	m := &MemoryMonitor{Pool: &Pool{}}
	root := fileURI(writeMemoryFiles(t))
	var g sync.WaitGroup
	for range 3 {
		g.Go(func() {
			for range 12 {
				w := memoryWorkspace(m.Pool)
				w.scan(root)
				if busy := m.begin("textDocument/definition"); busy != nil {
					busy.Add(-1)
				}
				w.close()
			}
		})
	}
	g.Go(func() {
		for range 12 {
			m.Start()
			m.Stop()
		}
	})
	g.Go(func() {
		for range 12 {
			m.Read()
		}
	})
	g.Wait()
	if last := m.Start().Current.Scans; *last != (ScanMemory{}) {
		t.Fatal(last)
	}
	m.Stop()
}

func BenchmarkMemoryRequest(b *testing.B) {
	for _, name := range []string{"off", "on"} {
		b.Run(name, func(b *testing.B) {
			m := &MemoryMonitor{Pool: &Pool{}}
			if name == "on" {
				m.Start()
				defer m.Stop()
			}
			b.ReportAllocs()
			for b.Loop() {
				if counter := m.begin("textDocument/references"); counter != nil {
					counter.Add(-1)
				}
			}
		})
	}
}

func BenchmarkMemorySample(b *testing.B) {
	m := &MemoryMonitor{Pool: &Pool{}}
	m.Start()
	defer m.Stop()
	counter := m.begin("textDocument/references")
	defer counter.Add(-1)
	b.ReportAllocs()
	for b.Loop() {
		m.Read()
	}
}

// A hot query also measures the dispatch hook in the context of a real
// index. No editor, network round-trip, or file reload in the timed loop.
func BenchmarkMemoryDefinition(b *testing.B) {
	root := writeMemoryFiles(b)
	pool := &Pool{}
	w := memoryWorkspace(pool)
	defer w.close()
	w.scan(fileURI(root))
	uri := fileURI(filepath.Join(root, "demo.go"))
	lookup := func() int { return len(w.goIndex.Definition(uri, protocol.Position{Line: 1, Character: 6})) }
	if lookup() != 1 {
		b.Fatal("definition missed")
	}
	for _, name := range []string{"off", "on"} {
		b.Run(name, func(b *testing.B) {
			m := &MemoryMonitor{Pool: pool}
			if name == "on" {
				m.Start()
				defer m.Stop()
			}
			b.ReportAllocs()
			for b.Loop() {
				counter := m.begin("textDocument/definition")
				if lookup() != 1 {
					b.Fatal("lost definition")
				}
				if counter != nil {
					counter.Add(-1)
				}
			}
		})
	}
}

func TestMemoryIdleWake(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := &MemoryMonitor{Pool: &Pool{}}
		defer m.Stop()
		m.Start()
		check := func(after time.Duration, want uint64) {
			t.Helper()
			time.Sleep(after)
			synctest.Wait()
			m.mu.Lock()
			n := m.report.Samples
			m.mu.Unlock()
			if n != want {
				t.Fatalf("after %v got %d samples, want %d", after, n, want)
			}
		}
		check(memoryInterval+time.Millisecond, 2)
		check(idleMemoryInterval/2, 2)
		check(idleMemoryInterval/2, 3)
		busy := m.begin("textDocument/references")
		check(memoryInterval+time.Millisecond, 4)
		check(memoryInterval, 5)
		busy.Add(-1)
		check(memoryInterval, 6)
		check(3*memoryInterval, 6)
		m.begin("initialize").Add(-1) // even a sub-tick burst gets a follow-up
		check(memoryInterval+time.Millisecond, 7)
	})
}
