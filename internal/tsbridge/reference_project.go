package tsbridge

import (
	"cmp"
	"context"
	"maps"
	"runtime"
	"slices"
	"sync"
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
	scope   *FileSet
	host    *referenceHost
}

const maxReferenceNodes = 9_000_000

// NewReferenceProject takes ownership of the submitted texts. Return nil
// for unsupported configurations or incomplete work so ordinary bounded
// lookups remain available. There is no path from this program to edits.
func NewReferenceProject(ctx context.Context, config string, scope *FileSet, texts map[string]string) *ReferenceProject {
	return newReferenceProject(ctx, config, scope, texts, maxReferenceNodes)
}

func newReferenceProject(ctx context.Context, config string, scope *FileSet, texts map[string]string, limit int64) (project *ReferenceProject) {
	defer func() {
		if recover() != nil {
			project = nil
		}
	}()
	if config == "" || ctx.Err() != nil {
		return nil
	}
	files := NewFileSet(texts)
	if scope == nil {
		scope = files
	}
	opts, host := referenceOptions(config, scope, files, limit)
	if host == nil {
		return nil
	}
	names := opts.Config.FileNames()
	// On larger projects one member of the existing parser group runs
	// the ordered resolver. Small or single-threaded builds retain the
	// simpler prepare-then-resolve path.
	if len(names) >= 32 && runtime.GOMAXPROCS(0) > 1 {
		prog := buildReferenceProgram(ctx, opts, host, texts)
		if prog == nil || ctx.Err() != nil || host.incomplete.Load() {
			return nil
		}
		return &ReferenceProject{program: prog, files: files, config: config, scope: scope, host: host}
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
		if nodes.Load() > limit {
			return
		}
		name := names[i]
		file := parseReferenceRoot(referenceParseOptions(opts, name), texts[name])
		if file != nil {
			nodes.Add(int64(file.NodeCount))
			parsed[i] = file
		}
	}) || nodes.Load() > limit {
		return nil
	}
	sources := make(map[ast.SourceFileParseOptions]*ast.SourceFile, len(parsed))
	for _, file := range parsed {
		if file == nil {
			return nil
		}
		sources[file.ParseOptions()] = file
	}
	host.CompilerHost = reuseHost{host.CompilerHost, sources}
	prog := compiler.NewProgram(opts)
	// The host does not need the extra parse table once imports resolve.
	clear(sources)
	if ctx.Err() != nil || host.incomplete.Load() {
		return nil
	}
	return &ReferenceProject{program: prog, files: files, config: config, scope: scope, host: host}
}

type referenceRoot struct {
	options ast.SourceFileParseOptions
	text    string
	once    sync.Once
	file    atomic.Pointer[ast.SourceFile]
}

// Root preparation uses only immutable parse options and source strings.
// The compiler host, FS and module resolver stay on the program worker.
type referenceRootHost struct {
	compiler.CompilerHost
	ctx           context.Context
	owner         *referenceHost
	roots         map[string]*referenceRoot
	preparedNodes atomic.Int64
}

func (h *referenceRootHost) prepare(root *referenceRoot) *ast.SourceFile {
	root.once.Do(func() {
		if h.ctx.Err() != nil || h.owner.incomplete.Load() {
			return
		}
		file := parseReferenceRoot(root.options, root.text)
		if file == nil || h.preparedNodes.Add(int64(file.NodeCount)) > h.owner.limit {
			h.owner.incomplete.Store(true)
			return
		}
		root.file.Store(file)
	})
	return root.file.Load()
}

func (h *referenceRootHost) GetSourceFile(opts ast.SourceFileParseOptions) *ast.SourceFile {
	if h.ctx.Err() != nil || h.owner.incomplete.Load() {
		return nil
	}
	if root := h.roots[opts.FileName]; root != nil {
		// Claim a root on demand or join its independent preparation.
		file := h.prepare(root)
		if file == nil {
			return nil
		}
		return currentSource(h.CompilerHost, opts, file)
	}
	return h.CompilerHost.GetSourceFile(opts)
}

func buildReferenceProgram(ctx context.Context, opts compiler.ProgramOptions, host *referenceHost, texts map[string]string) *compiler.Program {
	names := opts.Config.FileNames()
	h := &referenceRootHost{CompilerHost: host.CompilerHost, ctx: ctx, owner: host, roots: make(map[string]*referenceRoot, len(names))}
	roots := make([]referenceRoot, len(names))
	work := make([]*referenceRoot, len(names))
	for i, name := range names {
		if ctx.Err() != nil {
			return nil
		}
		root := &roots[i]
		root.options, root.text = referenceParseOptions(opts, name), texts[name]
		h.roots[name], work[i] = root, root
	}
	// Only the preparation order changes. FileNames and all include,
	// exclude, module resolution and node accounting rules stay intact.
	slices.SortFunc(work, func(a, b *referenceRoot) int { return cmp.Compare(len(b.text), len(a.text)) })
	// The lookup index is immutable from here on. Each entry publishes
	// only a completed parse after binding and node accounting. Never expose
	// this host, the checker, or any part of the build's mutable program.
	if scope := host.scope; scope != nil {
		ready := &preparedSources{roots: h.roots}
		if scope.pending.CompareAndSwap(nil, ready) {
			defer scope.pending.CompareAndSwap(ready, nil)
		}
	}
	host.CompilerHost = h
	defer func() { host.CompilerHost = h.CompilerHost }()
	var next atomic.Int64
	var program *compiler.Program
	ok := runFileWorkers(ctx, 4, func(slot int) {
		if slot == 0 {
			defer func() {
				if program == nil {
					host.incomplete.Store(true)
				}
			}()
			program = compiler.NewProgram(opts)
		}
		for ctx.Err() == nil && !host.incomplete.Load() {
			i := int(next.Add(1)) - 1
			if i >= len(work) {
				return
			}
			h.prepare(work[i])
		}
	})
	if !ok || host.incomplete.Load() {
		return nil
	}
	return program
}

func (p *ReferenceProject) Usable() bool {
	return p != nil && p.program != nil && !p.host.incomplete.Load()
}

// HasSource distinguishes actual dependencies from files in the same project
// directory that the compiler has excluded.
func (p *ReferenceProject) HasSource(name string) bool {
	return p.Usable() && p.files.Contains(name) && p.program.GetSourceFile(name) != nil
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
	opts, h := referenceOptions(p.config, p.scope, files, p.host.limit)
	if h == nil {
		return false
	}
	previous := p.host.nodes.Load() - int64(old.NodeCount)
	if previous < 0 {
		return false
	}
	h.nodes.Store(previous)
	prog, changed, replaced := p.program.ReuseProgram(old.Path(), opts.Host, nil)
	if !replaced || changed == nil || changed.Text() != text || ctx.Err() != nil || h.incomplete.Load() {
		return false
	}
	p.program, p.files, p.host = prog, files, h
	return true
}

// Navigation returns value locations only. A failed or cancelled compiler
// request invalidates the program, even if it produced a partial result.
func (p *ReferenceProject) Navigation(ctx context.Context, name string, q MemberQuery) (out MemberResult, ok bool) {
	defer func() {
		if recover() != nil || ctx.Err() != nil || !p.Usable() {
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
func MemberDeclarationAt(name, text string, offset int) bool {
	n := memberAt(name, text, offset)
	return n != nil && (ast.IsMethodDeclaration(n.Parent) || n.Parent.Kind == ast.KindMethodSignature) && n.Parent.Parent != nil && (ast.IsClassLike(n.Parent.Parent) || ast.IsInterfaceDeclaration(n.Parent.Parent))
}

// MemberAccessAt excludes comments, literals and malformed buffers from
// speculative compilation. Type resolution still belongs to the checker.
func MemberAccessAt(name, text string, offset int) bool {
	n := memberAt(name, text, offset)
	return n != nil && n.Parent.Kind == ast.KindPropertyAccessExpression
}

func memberAt(name, text string, offset int) (result *ast.Node) {
	defer func() {
		if recover() != nil {
			result = nil
		}
	}()
	f := parseBuffer(name, text)
	if len(f.Diagnostics()) != 0 {
		return nil
	}
	n := astnav.GetTouchingPropertyName(f, offset)
	if !isMember(n) {
		return nil
	}
	return n
}
