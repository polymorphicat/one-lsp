package server

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

// The first search excludes a pending file. It gains a real use before
// a watcher event, without a change in size or modification time.
func TestTSUnreportedNewCaller(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "app"), 0700); err != nil {
		t.Fatal(err)
	}
	write := tsGraphWriter(t, root)
	const model = "export class Store { save(value:number) { return value } }"
	const use = "import {Store} from '../model';\nnew Store().save(1)"
	target := write("model.ts", model)
	first := write("app/first.ts", use)
	blank := strings.Repeat(" ", len(use))
	later := write("app/later.ts", blank)
	for i := range tsFileLimit {
		write(fmt.Sprintf("app/noise%d.ts", i), "export {}")
	}
	s := tsSession(t, root)
	s.ctx = t.Context()
	doc := document{URI: target, Text: model, Version: 1}
	p := params{Document: doc, Position: protocol.Position{Character: uint32(strings.Index(model, "save"))}}
	s.changeDocument("textDocument/didOpen", p)
	check := func(want ...string) {
		t.Helper()
		result, failure := s.query(request{Method: "textDocument/references"}, p)
		if failure != nil {
			t.Fatal(failure)
		}
		var got []string
		for _, loc := range result.([]protocol.Location) {
			got = append(got, loc.URI)
		}
		if !slices.Equal(got, want) {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
	check(first)
	cached := s.manifest.tsReferences
	path := filePath(later)
	if cached == nil || cached.project != nil || s.manifest.files[path] != "" || !s.manifest.tsWords[path].matches([]byte(blank)) {
		t.Fatal("expected a cached bounded answer and a pending negative candidate")
	}
	check(first)
	if s.manifest.tsReferences != cached {
		t.Fatal("unchanged search missed the cache")
	}
	stat, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(use), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, stat.ModTime(), stat.ModTime()); err != nil {
		t.Fatal(err)
	}
	check(first, later)
	p.Context.IncludeDeclaration = true
	check(first, later, target)
}

func TestTSUnreportedNewCandidate(t *testing.T) {
	v, in, target := callerReadFixture(t)
	caller := filepath.Join(in.root, "f220.ts")
	const use = "api.keep()"
	current := strings.Repeat(" ", len(use))
	v.read = func(p string) []byte {
		if p == caller {
			return []byte(current)
		}
		return []byte(" ")
	}
	v.projectReader = func() tsProjectReader { return func(f *tsProjectInput, _ bool) []byte { return v.read(f.path) } }
	if got := v.tsCallerCandidates(in, target, "keep", false); len(got) != 0 {
		t.Fatal(got)
	}
	current = use
	if got := v.tsCallerCandidates(in, target, "keep", false); len(got) != 1 || got[0].name != filepath.ToSlash(caller) {
		t.Fatalf("new candidate=%v", got)
	}
}
