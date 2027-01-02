// Package tsbridge isolates the pinned TypeScript Go port's internal API.
// It is a local One LSP module. It has no access to a real OS filesystem,
// plugins, a command line, emitters or an external language server.
package tsbridge

import (
	"context"
	"path"
	"strings"
	"sync"
	"weak"

	"github.com/microsoft/typescript-go/internal/ast"
	"github.com/microsoft/typescript-go/internal/bundled"
	"github.com/microsoft/typescript-go/internal/compiler"
	"github.com/microsoft/typescript-go/internal/core"
	"github.com/microsoft/typescript-go/internal/diagnostics"
	"github.com/microsoft/typescript-go/internal/tsoptions"
)

type Diagnostic struct {
	Start, End int // UTF-8 byte offsets
	Code       int32
	Message    string
}

// Check keeps the program local to one request. The active file and its
// configured declarations can only read from the caller's manifest.
func Check(ctx context.Context, name, config string, js bool, files *FileSet, read func(string) (string, bool)) (out []Diagnostic, reason string) {
	// A compiler invariant failure must not terminate other daemon clients.
	defer func() {
		if recover() != nil {
			out = nil
			reason = "typescriptUnavailable"
		}
	}()
	if ctx.Err() != nil {
		return nil, "typescriptUnavailable"
	}
	prog, reason := newProgram([]string{name}, config, js, files, read)
	file := prog.GetSourceFile(name)
	if file == nil || ctx.Err() != nil {
		return nil, "typescriptUnavailable"
	}
	var message func(*ast.Diagnostic) string
	message = func(d *ast.Diagnostic) string {
		msg := d.String()
		for _, c := range d.MessageChain() {
			msg += "\n" + message(c)
		}
		return msg
	}
	const limit = 100
	collect := func(items []*ast.Diagnostic) {
		for _, d := range items {
			if d.File() != file || d.Category() != diagnostics.CategoryError {
				continue
			}
			switch d.Code() {
			case 2307, 2792, 7016, 2688, 2875:
				// Packages outside the submitted version are deliberately hidden.
				reason = "typescriptMissingDependency"
				continue
			}
			out = append(out, Diagnostic{d.Pos(), d.End(), d.Code(), strings.Clone(message(d))})
			if len(out) >= limit {
				reason = "typescriptDiagnosticLimit"
				return
			}
		}
	}
	// The compiler applies file directives after reading project options.
	// @ts-check can override checkJs, and @ts-nocheck still allows syntax errors.
	skip := prog.SkipTypeChecking(file, false)
	if skip {
		reason = "typescriptCheckDisabled"
	}
	collect(prog.GetSyntacticDiagnostics(ctx, file))
	if !skip && len(out) < limit && ctx.Err() == nil {
		collect(prog.GetSemanticDiagnostics(ctx, file))
	}
	if ctx.Err() != nil {
		return nil, "typescriptUnavailable"
	}
	return out, reason
}

// newProgram only sees submitted files and bundled declarations. Both diagnostics
// and member queries use the same TypeScript settings and resolution rules.
func newProgram(roots []string, config string, js bool, files *FileSet, read func(string) (string, bool)) (*compiler.Program, string) {
	options, reason := programOptions(roots, config, js, files, read, false)
	return compiler.NewProgram(options), reason
}

func programOptions(roots []string, config string, js bool, files *FileSet, read func(string) (string, bool), interactive bool) (compiler.ProgramOptions, string) {
	reason := ""
	// A nil list asks the compiler to select the project's roots. Normal
	// bounded requests always supply the active file first.
	entry := config
	if roots != nil {
		entry = roots[0]
	}
	view := &overlay{FileSet: files, read: read}
	fs := bundled.WrapFS(view)
	host := libraryHost{compiler.NewCompilerHost(path.Dir(entry), fs, bundled.LibPath(), nil, nil, nil)}
	opts := &core.CompilerOptions{Module: core.ModuleKindESNext, ModuleResolution: core.ModuleResolutionKindBundler, Target: core.ScriptTargetES2022, Jsx: core.JsxEmitPreserve, Strict: core.TSTrue}
	if js {
		opts.Strict = core.TSFalse
	}
	if config != "" {
		// A .d.ts file can define globals and JSX without an import. Ask the
		// compiler to resolve files/include/exclude only for bounded sets.
		ambient := !js && len(roots) == 1 && files.ambient
		view.optionsOnly = interactive && !ambient
		parsed, errs := tsoptions.GetParsedCommandLineOfConfigFile(config, nil, nil, host, nil)
		view.optionsOnly = false
		if parsed != nil {
			opts = parsed.CompilerOptions()
			if roots == nil {
				for _, name := range parsed.FileNames() {
					if files.Contains(name) {
						roots = append(roots, name)
					}
				}
			} else if ambient || !interactive && !js {
				roots = append(roots, files.declarationRoots(roots[0], parsed)...)
			}
		}
		if len(errs) > 0 || parsed == nil || len(parsed.GetConfigFileParsingDiagnostics()) != 0 {
			reason = "typescriptConfigPartial"
		}
	}
	// Existing TypeScript projects resolve explicit paths substitutions
	// relative to baseUrl. The Go resolver only consults PathsBasePath.
	// Use the compiler's normalized option, without adding a wildcard or
	// allowing any lookup beyond the submitted files.
	if opts.BaseUrl != "" && opts.Paths != nil {
		opts.PathsBasePath = opts.BaseUrl
	}
	opts.NoEmit = core.TSTrue
	opts.SkipLibCheck = core.TSTrue
	if js || opts.AllowJs == core.TSUnknown {
		opts.AllowJs = core.TSTrue
	}
	if js && opts.CheckJs == core.TSUnknown {
		opts.CheckJs = core.TSTrue
	}
	cfg := &tsoptions.ParsedCommandLine{ParsedConfig: &tsoptions.ParsedOptions{FileNames: roots, CompilerOptions: opts}}
	return compiler.ProgramOptions{Config: cfg, Host: host, SingleThreaded: core.TSTrue}, reason
}

// Like the TypeScript project service, reuse parsed libraries across successive
// checks. Only immutable declarations embedded in this executable can enter the
// map. Weak references cannot keep even these trees alive after the last use.
type libraryHost struct{ compiler.CompilerHost }

var libraries sync.Map // ast.SourceFileParseOptions -> weak.Pointer[ast.SourceFile]

func (h libraryHost) GetSourceFile(opts ast.SourceFileParseOptions) *ast.SourceFile {
	if !bundled.Embedded || !bundled.IsBundled(opts.FileName) {
		return javascriptSource(h.CompilerHost.GetSourceFile(opts))
	}
	if cached, ok := libraries.Load(opts); ok {
		if file := cached.(weak.Pointer[ast.SourceFile]).Value(); file != nil {
			return file
		}
	}
	file := h.CompilerHost.GetSourceFile(opts)
	if file != nil {
		libraries.Store(opts, weak.Make(file))
	}
	return file
}
