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
	if c == nil {
		return
	}
	const maxFiles = 64
	remainingBytes, remainingNodes := 1<<20, 128000
	next := CompletionCache{dependencies: make(map[ast.SourceFileParseOptions]*ast.SourceFile)}
	for _, file := range sources {
		if bundled.Embedded && bundled.IsBundled(file.FileName()) {
			next.libraries = append(next.libraries, file)
			continue
		}
		if file.FileName() == active || len(next.dependencies) >= maxFiles || len(file.Text()) > remainingBytes || file.NodeCount > remainingNodes {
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

// As in the compiler's own parse cache, the parse options and file contents
// must both match. Always ask the current overlay, even without a watcher
// notification. This also preserves file limits and snapshot version checks.
func (h reuseHost) GetSourceFile(opts ast.SourceFileParseOptions) *ast.SourceFile {
	if file := h.dependencies[opts]; file != nil {
		text, ok := h.FS().ReadFile(opts.FileName)
		if !ok {
			return nil
		}
		if text == file.Text() {
			return file
		}
	}
	return h.CompilerHost.GetSourceFile(opts)
}
