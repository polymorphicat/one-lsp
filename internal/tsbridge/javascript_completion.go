package tsbridge

import (
	"context"

	"github.com/microsoft/typescript-go/internal/ast"
	"github.com/microsoft/typescript-go/internal/bundled"
	"github.com/microsoft/typescript-go/internal/compiler"
	"github.com/microsoft/typescript-go/internal/core"
	"github.com/microsoft/typescript-go/internal/module"
	"github.com/microsoft/typescript-go/internal/tspath"
)

// JavaScript projects can link their entire application through JSDoc
// imports alone. Reserve the completion budget breadth-first, before a
// dependency's own imports can crowd out a direct require of the buffer.
type completionHost struct {
	compiler.CompilerHost
	files map[string]*ast.SourceFile
}

const completionSources = 24

func javascriptCompletionHost(ctx context.Context, name string, opts compiler.ProgramOptions) completionHost {
	return javascriptNearbyHost(ctx, name, opts, completionSources)
}

func javascriptNearbyHost(ctx context.Context, name string, opts compiler.ProgramOptions, directLimit int) completionHost {
	maxSources := completionSources
	h := completionHost{opts.Host, map[string]*ast.SourceFile{name: nil}}
	options := opts.Config.CompilerOptions()
	resolver := module.NewResolver(opts.Host, options, "", "", nil)
	queue := []string{name}
	for i := 0; i < len(queue) && len(queue) < maxSources && ctx.Err() == nil; i++ {
		path := queue[i]
		file := opts.Host.GetSourceFile(ast.SourceFileParseOptions{
			FileName: path, Path: tspath.Path(path),
			ExternalModuleIndicatorOptions: ast.GetExternalModuleIndicatorOptions(path, options, ast.SourceFileMetaData{}),
		})
		if file == nil {
			continue
		}
		h.files[path] = file
		// Hover and signature queries can reserve more slots for a wide
		// entry file. A busy transitive dependency cannot raise the limit.
		if i == 0 {
			maxSources = max(maxSources, min(directLimit, len(file.Imports())+1))
		}
		for _, spec := range file.Imports() {
			if ctx.Err() != nil {
				return h
			}
			// This pass admits candidates only. The compiler still performs
			// final resolution with each use's module mode and source metadata.
			mode := core.ResolutionModeNone
			if ast.IsRequireCall(spec.Parent, false) {
				mode = core.ResolutionModeCommonJS
			}
			resolved, _ := resolver.ResolveModuleName(spec.Text(), path, mode, nil)
			if !resolved.IsResolved() {
				continue
			}
			dep := resolved.ResolvedFileName
			if _, known := h.files[dep]; !known {
				h.files[dep] = nil
				queue = append(queue, dep)
				if len(queue) >= maxSources {
					break
				}
			}
		}
	}
	return h
}

func (h completionHost) GetSourceFile(opts ast.SourceFileParseOptions) *ast.SourceFile {
	file, known := h.files[opts.FileName]
	if !known && !bundled.IsBundled(opts.FileName) {
		return nil
	}
	if file != nil && file.ParseOptions() == opts {
		return file
	}
	return h.CompilerHost.GetSourceFile(opts)
}
