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
	files := parseReferenceRoots(t.Context(), options, names)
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
	if len(parseReferenceRoots(ctx, options, names)) != 0 || len(reads) > 0 {
		t.Fatal("cancelled batch performed work")
	}
}
