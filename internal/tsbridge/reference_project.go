package tsbridge

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"sync/atomic"

	"github.com/microsoft/typescript-go/internal/ast"
	"github.com/microsoft/typescript-go/internal/astnav"
	"github.com/microsoft/typescript-go/internal/compiler"
)

// ReferenceProject belongs to one ordered editor session. Unlike a batch,
// the host can outlive a request. It reads only its own immutable overlay.
type ReferenceProject struct {
	program *compiler.Program
	files   *FileSet
	config  string
	nodes   int64
}

const maxReferenceNodes = 9_000_000

// NewReferenceProject takes ownership of the submitted texts. Return nil
// for unsupported configurations or incomplete work so ordinary bounded
// lookups remain available. There is no path from this program to edits.
func NewReferenceProject(ctx context.Context, config string, texts map[string]string) (project *ReferenceProject) {
	defer func() {
		if recover() != nil {
			project = nil
		}
	}()
	if config == "" || ctx.Err() != nil {
		return nil
	}
	files := NewFileSet(texts)
	read := func(name string) (string, bool) {
		text, ok := texts[name]
		return text, ok
	}
	opts, reason := programOptions(nil, config, false, files, read, false)
	if reason != "" || opts.Config == nil {
		return nil
	}
	names := opts.Config.FileNames()
	if len(names) == 0 {
		return nil
	}
	// Keep resolution and the checker single-threaded. Only independent
	// parses run in parallel, with cancellation and a shared node budget.
	var nodes atomic.Int64
	// Schedule large roots first so a large declaration file does not
	// leave one worker running alone. Keep compiler resolution order intact.
	names = slices.Clone(names)
	slices.SortFunc(names, func(a, b string) int { return cmp.Compare(len(texts[b]), len(texts[a])) })
	parsed := make([]*ast.SourceFile, len(names))
	if !runFileWorkers(ctx, len(names), func(i int) {
		if nodes.Load() > maxReferenceNodes {
			return
		}
		name := names[i]
		file := parseReferenceRoot(referenceParseOptions(opts, name), texts[name])
		if file != nil {
			nodes.Add(int64(file.NodeCount))
			parsed[i] = file
		}
	}) || nodes.Load() > maxReferenceNodes {
		return nil
	}
	sources := make(map[ast.SourceFileParseOptions]*ast.SourceFile, len(parsed))
	for _, file := range parsed {
		if file == nil {
			return nil
		}
		sources[file.ParseOptions()] = file
	}
	opts.Host = reuseHost{opts.Host, sources}
	prog := compiler.NewProgram(opts)
	// The host does not need the extra parse table once imports resolve.
	clear(sources)
	if ctx.Err() != nil {
		return nil
	}
	return &ReferenceProject{program: prog, files: files, config: config, nodes: nodes.Load()}
}

func (p *ReferenceProject) Usable() bool {
	return p != nil && p.program != nil
}

// Matches compares against the immutable input used by the compiler.
func (p *ReferenceProject) Matches(name, text string) bool {
	if !p.Usable() {
		return false
	}
	value, ok := p.files.files[name]
	return ok && text == value
}

// Update replaces one open source while preserving the parse trees of its
// unchanged neighbours. The compiler must accept the new file structure.
// A changed import graph takes the ordinary fresh-program path.
func (p *ReferenceProject) Update(ctx context.Context, name, text string) (ok bool) {
	defer func() {
		if recover() != nil || ctx.Err() != nil {
			p.program = nil
			ok = false
		}
	}()
	if !p.Usable() || ctx.Err() != nil || !p.files.Contains(name) {
		return false
	}
	old := p.program.GetSourceFile(name)
	if old == nil {
		return false
	}
	values := maps.Clone(p.files.files)
	values[name] = text
	files := NewFileSet(values)
	opts, reason := programOptions(nil, p.config, false, files, func(path string) (string, bool) {
		src, ok := values[path]
		return src, ok
	}, false)
	if reason != "" {
		return false
	}
	prog, changed, replaced := p.program.ReuseProgram(old.Path(), opts.Host, nil)
	if !replaced || changed == nil || changed.Text() != text || ctx.Err() != nil {
		return false
	}
	n := p.nodes + int64(changed.NodeCount) - int64(old.NodeCount)
	if n > maxReferenceNodes {
		return false
	}
	p.program, p.files, p.nodes = prog, files, n
	return true
}

// Navigation returns value locations only. A failed or cancelled compiler
// request invalidates the program, even if it produced a partial result.
func (p *ReferenceProject) Navigation(ctx context.Context, name string, q MemberQuery) (out MemberResult, ok bool) {
	defer func() {
		if recover() != nil || ctx.Err() != nil {
			p.program = nil
			out, ok = MemberResult{}, false
		}
	}()
	if q.JavaScript || (q.Method != "textDocument/references" && q.Method != "textDocument/definition") || p.program == nil || ctx.Err() != nil || !p.files.Contains(name) {
		return out, false
	}
	file := p.program.GetSourceFile(name)
	if file == nil {
		return out, false
	}
	q = MemberQuery{Method: q.Method, At: q.At, Offset: q.Offset, IncludeDeclaration: q.IncludeDeclaration,
		MergedDeclaration: q.MergedDeclaration, CallableBinding: q.CallableBinding}
	return queryMembers(ctx, p.program, file, []string{name}, p.files, q, "")
}

// MemberDeclarationAt is an admission hint only. The checker must still
// prove a unique project target before answering a query.
func MemberDeclarationAt(name, text string, offset int) (ok bool) {
	defer func() {
		if recover() != nil {
			ok = false
		}
	}()
	f := parseBuffer(name, text)
	if len(f.Diagnostics()) != 0 {
		return false
	}
	n := astnav.GetTouchingPropertyName(f, offset)
	return isMember(n) && (ast.IsMethodDeclaration(n.Parent) || n.Parent.Kind == ast.KindMethodSignature) && n.Parent.Parent != nil && (ast.IsClassLike(n.Parent.Parent) || ast.IsInterfaceDeclaration(n.Parent.Parent))
}
