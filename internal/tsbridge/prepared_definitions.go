package tsbridge

import (
	"github.com/microsoft/typescript-go/internal/ast"
	"github.com/microsoft/typescript-go/internal/compiler"
	"github.com/microsoft/typescript-go/internal/core"
)

type preparedSources struct {
	roots map[string]*referenceRoot
}

type preparedHost struct {
	compiler.CompilerHost
	scope *FileSet
}

// Never join a background parser for a bounded query. Only ordinary,
// fully published TypeScript trees can enter another program.
func (h preparedHost) GetSourceFile(opts ast.SourceFileParseOptions) *ast.SourceFile {
	return currentSource(h.CompilerHost, opts, h.scope.pending.Load().candidate(opts))
}

func (p *preparedSources) candidate(opts ast.SourceFileParseOptions) *ast.SourceFile {
	if p == nil {
		return nil
	}
	root := p.roots[opts.FileName]
	if root == nil || root.options != opts {
		return nil
	}
	f := root.file.Load()
	if f == nil || f.IsDeclarationFile || f.ContentMapper() != "" || f.SpanMap() != nil {
		return nil
	}
	if f.ScriptKind != core.ScriptKindTS && f.ScriptKind != core.ScriptKindTSX {
		return nil
	}
	return f
}
