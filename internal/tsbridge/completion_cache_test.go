package tsbridge

import (
	"fmt"
	"strings"
	"testing"

	"github.com/microsoft/typescript-go/internal/ast"
	"github.com/microsoft/typescript-go/internal/tspath"
)

func TestDependencyReuseRequiresCurrentBytesAndParseOptions(t *testing.T) {
	const active = "/root/main.ts"
	const dep = "/root/model.ts"
	text := "export const abc=1"
	visible := true
	reads := 0
	files := NewFileSet(map[string]string{active: "", dep: ""})
	options, _ := programOptions([]string{active}, "", false, files, func(name string) (string, bool) {
		reads++
		return text, visible && name == dep
	}, true)
	key := ast.SourceFileParseOptions{FileName: dep, Path: tspath.Path(dep)}
	original := options.Host.GetSourceFile(key)
	if original == nil {
		t.Fatal("missing source")
	}
	var cache CompletionCache
	cache.remember(active, []*ast.SourceFile{original})
	host := reuseHost{options.Host, cache.dependencies}
	if got := host.GetSourceFile(key); got != original || reads != 2 {
		t.Fatal("did not check and reuse the same parse")
	}
	other := key
	other.ExternalModuleIndicatorOptions.Force = true
	if got := host.GetSourceFile(other); got == nil || got == original {
		t.Fatal("changed parse mode reused old tree")
	}
	text = "export const xyz=1"
	if got := host.GetSourceFile(key); got == nil || got == original || got.Text() != text {
		t.Fatal("same sized edit returned stale tree")
	}
	visible = false
	if got := host.GetSourceFile(key); got != nil {
		t.Fatal("cached file survived failed version validation")
	}
}

func TestDependencyCacheBoundedToLastGraph(t *testing.T) {
	const active = "/doc.ts"
	var sources []*ast.SourceFile
	for i := range 80 {
		sources = append(sources, parseBuffer(fmt.Sprintf("/dependency%d.ts", i), "export const a=1;"))
	}
	var cache CompletionCache
	cache.remember(active, sources)
	if len(cache.dependencies) != 64 {
		t.Fatal(len(cache.dependencies))
	}
	large := parseBuffer("/big.ts", "//"+strings.Repeat("a", 1<<20))
	current := parseBuffer(active, "const d=1;")
	cache.remember(active, []*ast.SourceFile{current, large, sources[76]})
	if len(cache.dependencies) != 1 || cache.dependencies[sources[76].ParseOptions()] != sources[76] {
		t.Fatal("retained stale, active or oversized parse")
	}
}

func TestBatchCacheKeepsImportsButNotCallers(t *testing.T) {
	current := parseBuffer("/target.ts", "export class Store { get() {} }")
	caller := parseBuffer("/use.ts", "import { Store } from './target'; new Store().get()")
	large := parseBuffer("/big.ts", "//"+strings.Repeat("a", 3<<20))
	sources := []*ast.SourceFile{caller, current, large}
	for i := range 150 {
		sources = append(sources, parseBuffer(fmt.Sprintf("/dependency%d.ts", i), "export const a=1;"))
	}
	var cache CompletionCache
	cache.rememberImports([]string{caller.FileName()}, sources)
	if len(cache.dependencies) != 128 || cache.dependencies[current.ParseOptions()] != current ||
		cache.dependencies[caller.ParseOptions()] != nil || cache.dependencies[large.ParseOptions()] != nil {
		t.Fatal("expected only a bounded set of shared dependencies and the target")
	}
	cache.rememberImports(nil, sources[3:4])
	if len(cache.dependencies) != 1 || cache.dependencies[current.ParseOptions()] != nil {
		t.Fatal("retained the previous batch")
	}
}

// The full program and the completion program use identical compiler options.
// Only the discarded tsconfig source list can differ.
func TestCompletionOptionsUseCurrentConfig(t *testing.T) {
	const config = "/p/tsconfig.json"
	const name = "/p/main.ts"
	const dep = "/p/src/model.ts"
	texts := map[string]string{config: `{"extends":"./base.json","include":["src/**/*.ts","main.ts"]}`, name: "", dep: ""}
	const base = "/p/base.json"
	texts[base] = `{"compilerOptions":{"target":"ES2018","strict":true,"baseUrl":".","paths":{"@/*":["src/*"]}}}`
	files := NewFileSet(map[string]string{config: "", base: "", name: "", dep: ""})
	read := func(p string) (string, bool) { text, ok := texts[p]; return text, ok }
	for _, target := range []string{"ES2018", "ES2022"} {
		texts[base] = strings.Replace(texts[base], "ES2018", target, 1)
		full, _ := programOptions([]string{name}, config, false, files, read, false)
		completion, _ := programOptions([]string{name}, config, false, files, read, true)
		a, b := full.Config.CompilerOptions(), completion.Config.CompilerOptions()
		if a.Target != b.Target || a.Strict != b.Strict || a.BaseUrl != b.BaseUrl || a.Paths == nil || b.Paths == nil {
			t.Fatalf("options differ on %s", target)
		}
		if !completion.Host.FS().FileExists(dep) || len(completion.Host.FS().GetAccessibleEntries("/p/src").Files) != 1 {
			t.Fatal("compiler still has restricted directory listing")
		}
	}
}
