package tsbridge

import (
	"context"
	"fmt"
	"maps"
	"runtime"
	"slices"
	"testing"
)

func TestReferenceBatchReadsSeriallyAndUsesCurrentText(t *testing.T) {
	old := runtime.GOMAXPROCS(2)
	defer runtime.GOMAXPROCS(old)
	var names []string
	input := make(map[string]string)
	for i := range 32 {
		name := fmt.Sprintf("/root/use%d.ts", i)
		names = append(names, name)
		input[name] = fmt.Sprintf("export const value = %d", i)
	}
	var reads []string
	options, _ := programOptions(names, "", false, NewFileSet(maps.Clone(input)), func(name string) (string, bool) {
		reads = append(reads, name)
		text, ok := input[name]
		return text, ok
	}, false)
	delete(input, names[7])
	files, hints := parseReferenceRoots(t.Context(), options, names, "", false)
	if len(hints) != 0 {
		t.Fatal("collected receiver hints without a member")
	}
	if !slices.Equal(names, reads) || len(files) != len(input) {
		t.Fatalf("ordered reads %v, parsed %d", reads, len(files))
	}
	for name, src := range input {
		f := files[referenceParseOptions(options, name)]
		if f == nil || !f.IsBound() || f.Text() != src {
			t.Fatalf("bad preparse for %s", name)
		}
	}
	host := reuseHost{options.Host, files}
	key := referenceParseOptions(options, names[0])
	if host.GetSourceFile(key) != files[key] {
		t.Fatal("missed tree for identical version")
	}
	input[names[0]] = "export const value = 9"
	if got := host.GetSourceFile(key); got == nil || got.Text() != input[names[0]] || got == files[key] {
		t.Fatal("stale caller tree after edit")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	reads = nil
	if files, _ := parseReferenceRoots(ctx, options, names, "", false); len(files) != 0 || len(reads) > 0 {
		t.Fatal("cancelled batch performed work")
	}
}

func TestFileWorkersDrainCancelAndRecover(t *testing.T) {
	seen := make([]int, 80)
	if !runFileWorkers(t.Context(), len(seen), func(i int) { seen[i]++ }) {
		t.Fatal("valid work failed")
	}
	for i, n := range seen {
		if n != 1 {
			t.Fatalf("item %d ran %d times", i, n)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	prior := slices.Clone(seen)
	if runFileWorkers(ctx, len(seen), func(i int) { seen[i]++ }) || !slices.Equal(seen, prior) {
		t.Fatal("cancelled work ran")
	}
	if runFileWorkers(t.Context(), len(seen), func(i int) {
		if i == 3 {
			panic("binding failure")
		}
	}) {
		t.Fatal("worker panic ignored")
	}
}

func TestReferenceRootsKeepImportOrderAndSeparateMembers(t *testing.T) {
	old := runtime.GOMAXPROCS(3)
	defer runtime.GOMAXPROCS(old)
	const source = `import { register } from "./event";
import type { View } from "./view";
import type { Store } from "./store";
register(item => item.trace());
function render(view:View, store: Store) { store.trace(); view.render() }`
	input := map[string]string{}
	var roots []string
	for i := range 24 {
		name := fmt.Sprintf("/root/%02d.ts", i)
		input[name] = source
		roots = append(roots, name)
	}
	opts, _ := programOptions(roots, "", false, NewFileSet(maps.Clone(input)), func(path string) (string, bool) {
		text, ok := input[path]
		return text, ok
	}, false)
	for _, method := range []string{"textDocument/references", "textDocument/implementation"} {
		impl := method == "textDocument/implementation"
		files, hints := parseReferenceRoots(t.Context(), opts, roots, "trace", impl)
		if len(hints) != len(roots) {
			t.Fatalf("prepared %d of %d roots", len(hints), len(roots))
		}
		q := MemberQuery{Method: method, ReferenceName: "trace"}
		q.ReserveImports = func(inspect ReceiverImports) {
			for _, root := range roots {
				f := files[referenceParseOptions(opts, root)]
				for _, name := range []string{"trace", "render", ""} {
					want, context := receiverImports(t.Context(), f, name, impl)
					got, extra := inspect(root, name)
					if !slices.Equal(got, want) || !slices.Equal(extra, context) {
						t.Fatalf("%s %s got %v %v, expected %v %v", method, name, got, extra, want, context)
					}
				}
			}
		}
		prepareReferenceImports(t.Context(), opts, roots, q)
	}
}

func TestPreparedGraphHasBoundSourcesWithoutExtraReads(t *testing.T) {
	old := runtime.GOMAXPROCS(3)
	defer runtime.GOMAXPROCS(old)
	var roots []string
	text := map[string]string{}
	for i := range 40 {
		name := fmt.Sprintf("/pkg/lib%d.ts", i)
		roots = append(roots, name)
		text[name] = fmt.Sprintf("export function method%d() { return %d }", i, i)
	}
	n := 0
	prog, _ := newProgram(roots, "", false, NewFileSet(maps.Clone(text)), func(name string) (string, bool) { n++; src, ok := text[name]; return src, ok })
	before := n
	if !prepareNavigationSources(t.Context(), prog.SourceFiles(), true) {
		t.Fatal("preparation failed")
	}
	if n != before {
		t.Fatalf("files reread %d -> %d", before, n)
	}
	for i, name := range roots {
		f := prog.GetSourceFile(name)
		if f == nil || !f.IsBound() {
			t.Fatalf("unbound source %s", name)
		}
		if _, hit := f.GetNameTable()[fmt.Sprintf("method%d", i)]; !hit {
			t.Fatalf("missing method in %s", name)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if prepareNavigationSources(ctx, prog.SourceFiles(), false) {
		t.Fatal("cancelled graph accepted")
	}
}
