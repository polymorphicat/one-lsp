package tsbridge

import (
	"github.com/microsoft/typescript-go/internal/ast"
	"github.com/microsoft/typescript-go/internal/bundled"
	"github.com/microsoft/typescript-go/internal/compiler"
)

// CompletionCache belongs to a single ordered session. A new interactive
// query replaces the previous graph. No program, checker or reader is retained.
type CompletionCache struct {
	// Keep the weak shared lookup warm only for the libraries in use.
	libraries    []*ast.SourceFile
	dependencies map[ast.SourceFileParseOptions]*ast.SourceFile
}

func (c *CompletionCache) remember(active string, sources []*ast.SourceFile) {
	c.retain(map[string]bool{active: true}, sources, 64, 1<<20, 128000)
}

// Only the declaration and imported modules are common between caller
// batches. This cache belongs to one reference request and is never saved
// on the editor. Keep at most one graph's dependency half.
func (c *CompletionCache) rememberImports(callers []string, sources []*ast.SourceFile) {
	skip := make(map[string]bool, len(callers))
	for _, name := range callers {
		skip[name] = true
	}
	c.retain(skip, sources, 128, 3<<20, 320000)
}

func (c *CompletionCache) retain(skip map[string]bool, sources []*ast.SourceFile, maxFiles, remainingBytes, remainingNodes int) {
	if c == nil {
		return
	}
	next := CompletionCache{dependencies: make(map[ast.SourceFileParseOptions]*ast.SourceFile)}
	for _, file := range sources {
		if bundled.Embedded && bundled.IsBundled(file.FileName()) {
			next.libraries = append(next.libraries, file)
			continue
		}
		if skip[file.FileName()] || len(next.dependencies) >= maxFiles || len(file.Text()) > remainingBytes || file.NodeCount > remainingNodes {
			continue
		}
		next.dependencies[file.ParseOptions()] = file
		remainingBytes -= len(file.Text())
		remainingNodes -= file.NodeCount
	}
	*c = next
}

type reuseHost struct {
	compiler.CompilerHost
	dependencies map[ast.SourceFileParseOptions]*ast.SourceFile
}

func (h reuseHost) GetSourceFile(opts ast.SourceFileParseOptions) *ast.SourceFile {
	return currentSource(h.CompilerHost, opts, h.dependencies[opts])
}

// A parse is only a candidate. Resolve through the current overlay even
// without a watcher event to enforce request limits and snapshot access.
func currentSource(host compiler.CompilerHost, opts ast.SourceFileParseOptions, file *ast.SourceFile) *ast.SourceFile {
	if file == nil || file.ParseOptions() != opts {
		return host.GetSourceFile(opts)
	}
	text, ok := host.FS().ReadFile(opts.FileName)
	if !ok {
		return nil
	}
	if text != file.Text() {
		return host.GetSourceFile(opts)
	}
	return file
}
