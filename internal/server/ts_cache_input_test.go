package server

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Isolate caller discovery from the subsequent compiler and RPC work.
func BenchmarkScriptCallerScan(b *testing.B) {
	root := b.TempDir()
	write := tsGraphWriter(b, root)
	const model = "export class Store { dispose() {} }"
	name := filePath(write("store.ts", model))
	const n = 256
	body := "import { Store } from './store';\n" + strings.Repeat("new Store().dispose();\n", 1024)
	for i := range n {
		write(fmt.Sprintf("use%d.ts", i), body)
	}
	s := tsSession(b, root)
	for _, mode := range []string{"owned", "scratch"} {
		b.Run(mode, func(b *testing.B) {
			b.ReportAllocs()
			b.SetBytes(int64(n * len(body)))
			v := s.typeView()
			v.projectReader = nil // Compare the two serial readers, not scheduling.
			if mode == "owned" {
				v.read = func(path string) []byte {
					data, _ := s.syntaxInput(fileURI(path))
					return data
				}
			}
			in, reason := v.tsInput(name, false, model)
			if in == nil {
				b.Fatal(reason)
			}
			scan := func() {
				if got := len(v.tsCallerCandidates(in, filepath.ToSlash(name), "dispose", false)); got != n {
					b.Fatalf("expected %d candidates, found %d", n, got)
				}
			}
			scan() // Build identical hints before timing both readers.
			for b.Loop() {
				scan()
			}
		})
	}
}

func TestScriptGraphOwnsInputsAfterScratchReuse(t *testing.T) {
	root := t.TempDir()
	write := tsGraphWriter(t, root)
	const first = "export const a = 1"
	const other = "export const b = 2"
	a := filePath(write("a.ts", first))
	b := filePath(write("b.js", other))
	use := filePath(write("use.ts", "import { a } from './a'"))
	s := tsSession(t, root, "typescript", "javascript")
	v := s.typeView()
	in, reason := v.tsInput(use, false, string(v.read(use)))
	if in == nil {
		t.Fatal(reason)
	}
	one, ok := in.read(filepath.ToSlash(a))
	if !ok {
		t.Fatal("missing first input")
	}
	two, ok := in.read(filepath.ToSlash(b))
	if !ok || two != other || !v.matchesScriptInput(b, sha256.Sum256([]byte(other))) {
		t.Fatal("missing second input")
	}
	if after, found := in.read(filepath.ToSlash(a)); !found || after != first || one != first {
		t.Fatal("borrowed input escaped into a compiler graph")
	}
}

// The scratch reader used on cache hits must recognize exactly the inputs
// accepted by the workspace reader, without depending on stat metadata.
func TestScriptCachedInputVersions(t *testing.T) {
	for _, name := range []string{"file.ts", "file.js", "tsconfig.json"} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			write := tsGraphWriter(t, root)
			first := strings.Repeat(" ", 1<<16) + "{}"
			other := strings.Repeat(" ", 1<<16) + "[]"
			uri := write(name, first)
			path := filePath(uri)
			s := tsSession(t, root, "typescript", "javascript")
			v := s.typeView()
			verify := func() {
				t.Helper()
				for _, text := range []string{first, other, ""} {
					data := v.read(path)
					want := data != nil && string(data) == text
					if v.matchesScriptInput(path, sha256.Sum256([]byte(text))) != want {
						t.Fatalf("wrong cached input for %d bytes, want match %v", len(text), want)
					}
				}
			}
			verify()
			s.remember(uri, fileKey(path, []byte(first)))
			verify()
			stat, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			write(name, other)
			if err := os.Chtimes(path, stat.ModTime(), stat.ModTime()); err != nil {
				t.Fatal(err)
			}
			verify()
			s.open[uri] = document{URI: uri, Text: other}
			verify()
			delete(s.open, uri)
			s.remember(uri, fileKey(path, []byte(other)))
			verify()
			write(name, "")
			s.remember(uri, fileKey(path, []byte{}))
			verify()
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			verify()
		})
	}
}
