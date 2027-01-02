package tsbridge

import (
	"slices"
	"sync/atomic"

	"github.com/microsoft/typescript-go/internal/ast"
	"github.com/microsoft/typescript-go/internal/bundled"
	"github.com/microsoft/typescript-go/internal/compiler"
)

// Resolve names against the complete authorized workspace. Only files whose
// immutable bytes belong to this project may enter the program. Removing
// other names before resolution could turn a missing primary import into
// a successful, but wrong, paths fallback.
type referenceHost struct {
	scope *FileSet
	compiler.CompilerHost
	incomplete atomic.Bool
	nodes      atomic.Int64
	limit      int64
}

func referenceOptions(config string, scope, files *FileSet, limit int64) (compiler.ProgramOptions, *referenceHost) {
	h := &referenceHost{limit: limit, scope: scope}
	read := func(name string) (string, bool) {
		text, ok := files.files[name]
		// The overlay checks scope membership before invoking read. Reaching
		// an omitted input means we cannot preserve this module graph.
		if !ok {
			h.incomplete.Store(true)
		}
		return text, ok
	}
	opts, reason := programOptions(nil, config, false, scope, read, false)
	if reason != "" || opts.Config == nil || h.incomplete.Load() {
		return compiler.ProgramOptions{}, nil
	}
	roots := slices.DeleteFunc(slices.Clone(opts.Config.FileNames()), func(n string) bool { return !files.Contains(n) })
	if len(roots) == 0 {
		return compiler.ProgramOptions{}, nil
	}
	opts.Config = opts.Config.WithFileNames(roots)
	h.CompilerHost = opts.Host
	opts.Host = h
	return opts, h
}

// This applies to actual compiler loads, including imported files outside
// files/include and files excluded as roots. The independent preparatory
// parse has its own early stop. Bundled libraries already have a bounded
// immutable source set and are shared via weak references.
func (h *referenceHost) GetSourceFile(opts ast.SourceFileParseOptions) *ast.SourceFile {
	if h.incomplete.Load() {
		return nil
	}
	file := h.CompilerHost.GetSourceFile(opts)
	if file != nil && !bundled.IsBundled(opts.FileName) && h.nodes.Add(int64(file.NodeCount)) > h.limit {
		h.incomplete.Store(true)
		return nil
	}
	return file
}
