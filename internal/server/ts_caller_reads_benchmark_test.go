package server

import (
	"fmt"
	"hash/maphash"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
)

// Both modes scan one workspace. Cold and warm describe the identifier
// hints, not the OS page cache. No compiler graph or RPC work is timed.
func BenchmarkTSCallerReadBatches(b *testing.B) {
	root := b.TempDir()
	write := tsGraphWriter(b, root)
	const model = "export class Store { flushChanges() {} }"
	const word = "flushChanges"
	target := filePath(write("store.ts", model))
	name := filepath.ToSlash(target)
	sizes := map[string]int{}
	var want []tsCaller
	for i := range 768 {
		var src strings.Builder
		fmt.Fprintf(&src, "import { Store } from './store';\nexport class Client%d {\n", i)
		// Vary module size and identifier density. A dollar-prefixed
		// identifier is a distinct spelling, even on Bloom collisions.
		for j := range 40 + (i*37)%240 {
			fmt.Fprintf(&src, "  public read%d(input: number): number { return input + %d; }\n", j, i+j)
		}
		if i%16 == 0 {
			src.WriteString("  commit(api: Store) { api.flushChanges(); }\n")
		} else {
			src.WriteString("  commit(api: Store) { api.$flushChanges(); }\n")
		}
		src.WriteString("}\n")
		p := filePath(write(fmt.Sprintf("client%04d.ts", i), src.String()))
		sizes[p] = src.Len()
		if i%16 == 0 {
			want = append(want, tsCaller{filepath.ToSlash(p), src.Len()})
		}
	}
	s := tsSession(b, root)
	s.ctx = b.Context()
	base := s.typeView()
	in, reason := base.tsInput(target, false, model)
	if in == nil {
		b.Fatal(reason)
	}
	// Derive a single warm mask using this process's random hash seed.
	base.projectReader = nil
	if got := base.tsCallerCandidates(in, name, word, false); !slices.Equal(got, want) {
		b.Fatalf("initial candidates=%d, want %d", len(got), len(want))
	}
	hints := s.manifest.tsWords
	if len(hints) != len(sizes) {
		b.Fatalf("hints=%d, want %d", len(hints), len(sizes))
	}
	warm := map[string]int{}
	hash := maphash.String(tsWordSeed, word)
	for p, n := range sizes {
		if hints[p].mayContain(hash) {
			warm[p] = n
		}
	}

	for _, state := range []string{"coldHints", "warmHints"} {
		expected := sizes
		cold := state == "coldHints"
		if !cold {
			expected = warm
		}
		var bytes int64
		for _, size := range expected {
			bytes += int64(size)
		}
		for _, mode := range []string{"serial", "live"} {
			b.Run(state+"/"+mode, func(b *testing.B) {
				view := s.typeView()
				if mode == "serial" {
					view.projectReader = nil
				}
				s.manifest.tsWords = hints
				if cold {
					s.manifest.tsWords = nil
				}
				// Count all paths, sizes and repeats outside the timed loop.
				// Include small batches that take the serial fast path.
				probe := view
				readSizes := map[string]int{}
				var mu sync.Mutex
				record := func(path string, data []byte) []byte {
					mu.Lock()
					if _, seen := readSizes[path]; seen || data == nil {
						readSizes[path] = -1
					} else {
						readSizes[path] = len(data)
					}
					mu.Unlock()
					return data
				}
				probe.read = func(path string) []byte { return record(path, view.read(path)) }
				if view.projectReader != nil {
					probe.projectReader = func() tsProjectReader {
						read := view.projectReader()
						return func(input *tsProjectInput, verify bool) []byte { return record(input.path, read(input, verify)) }
					}
				}
				got := probe.tsCallerCandidates(in, name, word, false)
				if !maps.Equal(readSizes, expected) || !slices.Equal(got, want) {
					b.Fatalf("unequal inputs or candidates: files=%d/%d hits=%d/%d", len(readSizes), len(expected), len(got), len(want))
				}
				b.ReportAllocs()
				b.SetBytes(bytes)
				for b.Loop() {
					if cold {
						s.manifest.tsWords = nil
					}
					if got := view.tsCallerCandidates(in, name, word, false); !slices.Equal(got, want) {
						b.Fatalf("candidates=%d, want %d", len(got), len(want))
					}
				}
				b.ReportMetric(float64(len(expected)), "files/op")
				b.ReportMetric(float64(bytes), "input-B/op")
				b.ReportMetric(float64(len(want)), "hits/op")
			})
		}
	}
}
