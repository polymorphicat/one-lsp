package tsbridge

import (
	"context"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/microsoft/typescript-go/internal/ast"
	"github.com/microsoft/typescript-go/internal/binder"
	"github.com/microsoft/typescript-go/internal/bundled"
	"github.com/microsoft/typescript-go/internal/compiler"
	"github.com/microsoft/typescript-go/internal/core"
	"github.com/microsoft/typescript-go/internal/parser"
	"github.com/microsoft/typescript-go/internal/tspath"
)

// MayReferTo uses the name table that the TypeScript language service
// consults before searching a file. A word in prose or a contextual keyword
// such as an accessor's "get" is insufficient to make the file a caller.
// Keep uncertain sources so the configured compiler still sees them.
func MayReferTo(name, text, member string) (possible bool) {
	defer func() {
		if recover() != nil {
			possible = true
		}
	}()
	f := parseBuffer(name, text)
	if len(f.Diagnostics()) != 0 || len(f.JSDiagnostics()) != 0 {
		return true
	}
	_, possible = f.GetNameTable()[member]
	return possible
}

// ReceiverImports selects imports used by a member receiver or, with an
// empty member, by the source file's class heritage clauses.
// This is a scheduling hint only. The checker resolves the actual base type.
type ReceiverImports func(name, member string) (direct, contextual []string)

// Inspect classes after loading configuration and ambient declarations.
// Reuse these source files only when the compiler asks for exactly the
// same parse options and content. This cache lives for one batch.
func prepareReferenceImports(ctx context.Context, opts compiler.ProgramOptions, roots []string, q MemberQuery) compiler.CompilerHost {
	implementation := q.Method == "textDocument/implementation"
	files, hints := parseReferenceRoots(ctx, opts, roots, q.ReferenceName, implementation)
	q.ReserveImports(func(name, member string) (direct, contextual []string) {
		if ctx.Err() != nil {
			return nil, nil
		}
		options := referenceParseOptions(opts, name)
		f := files[options]
		if ready, ok := hints[f]; ok && member == q.ReferenceName {
			return ready.direct, ready.contextual
		}
		if f == nil {
			f = opts.Host.GetSourceFile(options)
			if f == nil {
				return nil, nil
			}
			files[options] = f
		}
		return receiverImports(ctx, f, member, implementation)
	})
	return reuseHost{opts.Host, files}
}

func referenceParseOptions(opts compiler.ProgramOptions, name string) ast.SourceFileParseOptions {
	return ast.SourceFileParseOptions{
		FileName: name, Path: tspath.Path(name),
		ExternalModuleIndicatorOptions: ast.GetExternalModuleIndicatorOptions(name, opts.Config.CompilerOptions(), ast.SourceFileMetaData{}),
	}
}

type receiverHints struct{ direct, contextual []string }

// The server already reserved these roots in one bounded batch. Read them
// on the session loop, in order. Only immutable source strings and parser
// options enter the workers. The program still resolves imports and checks
// types serially, with the original byte and file limits.
func parseReferenceRoots(ctx context.Context, opts compiler.ProgramOptions, roots []string, member string, implementation bool) (map[ast.SourceFileParseOptions]*ast.SourceFile, map[*ast.SourceFile]receiverHints) {
	files := make(map[ast.SourceFileParseOptions]*ast.SourceFile)
	if len(roots) < 16 || runtime.GOMAXPROCS(0) < 2 {
		return files, nil
	}
	type job struct {
		opts  ast.SourceFileParseOptions
		text  string
		file  *ast.SourceFile
		hints receiverHints
		ready bool
	}
	jobs := make([]job, 0, len(roots))
	for _, name := range roots {
		if ctx.Err() != nil {
			return files, nil
		}
		if text, ok := opts.Host.FS().ReadFile(name); ok {
			jobs = append(jobs, job{opts: referenceParseOptions(opts, name), text: text})
		}
	}
	access := "." + member
	runFileWorkers(ctx, len(jobs), func(i int) {
		j := &jobs[i]
		j.file = parseReferenceRoot(j.opts, j.text)
		// Visit the caller while the worker has its tree. Resolving module
		// paths and choosing which imports fit still happens in root order.
		if j.file != nil && member != "" && strings.Contains(j.text, access) {
			j.hints.direct, j.hints.contextual = receiverImports(ctx, j.file, member, implementation)
			j.ready = true
		}
	})
	hints := make(map[*ast.SourceFile]receiverHints)
	for _, j := range jobs {
		if j.file != nil {
			files[j.opts] = j.file
			if j.ready {
				hints[j.file] = j.hints
			}
		}
	}
	return files, hints
}

// File binding and the name table are local to one source. Work on the
// compiler's final file list, without reading the host or changing which
// imports fit in the graph. Only the session worker runs the type checker.
func prepareNavigationSources(ctx context.Context, files []*ast.SourceFile, names bool) bool {
	if len(files) < 32 || runtime.GOMAXPROCS(0) < 2 {
		return ctx.Err() == nil
	}
	return runFileWorkers(ctx, len(files), func(i int) {
		f := files[i]
		if bundled.Embedded && bundled.IsBundled(f.FileName()) {
			return
		}
		binder.BindSourceFile(f)
		if names {
			f.GetNameTable()
		}
	})
}

// Source sizes can differ by several orders of magnitude. Claim the next
// file as a worker finishes, then join all workers even on cancellation.
func runFileWorkers(ctx context.Context, n int, run func(int)) bool {
	var wg sync.WaitGroup
	var next atomic.Int64
	var failed atomic.Bool
	for range min(n, 4, runtime.GOMAXPROCS(0)) {
		wg.Go(func() {
			defer func() {
				if recover() != nil {
					failed.Store(true)
				}
			}()
			for ctx.Err() == nil && !failed.Load() {
				i := int(next.Add(1)) - 1
				if i >= n {
					return
				}
				run(i)
			}
		})
	}
	wg.Wait()
	return !failed.Load() && ctx.Err() == nil
}

// A compiler panic in speculative work must fall back to the same guarded
// host path as an uncached file. Never expose a partially bound tree.
func parseReferenceRoot(opts ast.SourceFileParseOptions, text string) (file *ast.SourceFile) {
	defer func() {
		if recover() != nil {
			file = nil
		}
	}()
	file = javascriptSource(parser.ParseSourceFile(opts, text, core.EnsureScriptKindFromFileName(opts.FileName)))
	binder.BindSourceFile(file)
	// The reference search checks this file-local table before walking uses.
	// Materialize it alongside the bind instead of on the session goroutine.
	file.GetNameTable()
	return file
}

// An unannotated callback parameter can receive its type from a registration
// function or a contextual object. These are hints only. The checker still
// selects the overload and validates any resulting references.
func callbackSource(param *ast.Node) *ast.Node {
	fn := param.Parent
	if fn == nil || !ast.IsArrowFunction(fn) && !ast.IsFunctionExpression(fn) && !ast.IsMethodDeclaration(fn) {
		return nil
	}
	parent := fn.Parent
	if parent != nil && ast.IsPropertyAssignment(parent) {
		parent = parent.Parent
	}
	if parent != nil && ast.IsObjectLiteralExpression(parent) {
		parent = parent.Parent
	}
	if parent != nil {
		switch parent.Kind {
		case ast.KindCallExpression:
			return parent.Expression()
		case ast.KindVariableDeclaration, ast.KindTypeAssertionExpression, ast.KindAsExpression:
			return parent.Type()
		}
	}
	return nil
}

// Imported classes and receiver annotations can be several edges from the
// target. Names here only order the candidate dependencies. The language
// service still resolves overloads, aliases, shadowing and control flow.
func receiverImports(ctx context.Context, f *ast.SourceFile, member string, implementation bool) (names, contextual []string) {
	origins := map[string][]*ast.Node{}
	wanted := map[string]int{}
	var callbacks []*ast.Node
	inherited := member == ""
	var queue []string
	want := func(n *ast.Node) {
		if n != nil && ast.IsIdentifier(n) && wanted[n.Text()] == 0 {
			wanted[n.Text()] = len(queue) + 1
			queue = append(queue, n.Text())
		}
	}
	receiver := func(n *ast.Node) {
		for n != nil {
			switch n.Kind {
			case ast.KindParameter:
				if call := callbackSource(n); call != nil {
					callbacks = append(callbacks, call)
				}
				return
			case ast.KindThisKeyword, ast.KindSuperKeyword:
				inherited = true
				return
			case ast.KindPropertyAccessExpression:
				want(n.Name())
				n = n.Expression()
			case ast.KindCallExpression:
				// Generic factories and identity wrappers can return a
				// type supplied by a constructor or an explicit type argument.
				call := n.AsCallExpression()
				for _, arg := range call.Arguments.Nodes {
					if ast.IsNewExpression(arg) {
						want(arg.Expression())
					}
				}
				if call.TypeArguments != nil {
					for _, typ := range call.TypeArguments.Nodes {
						if typ.Kind == ast.KindTypeReference {
							want(typ.AsTypeReferenceNode().TypeName)
						}
					}
				}
				n = n.Expression()
			case ast.KindNewExpression, ast.KindNonNullExpression, ast.KindParenthesizedExpression, ast.KindAwaitExpression:
				n = n.Expression()
			case ast.KindTypeReference:
				n = n.AsTypeReferenceNode().TypeName
			case ast.KindArrayType:
				n = n.AsArrayTypeNode().ElementType
			default:
				want(n)
				return
			}
		}
	}
	var bases []*ast.Node
	var visit ast.Visitor
	visit = func(n *ast.Node) bool {
		if ctx.Err() != nil {
			return true
		}
		// A concrete override may implement a derived interface, even
		// when the member itself is declared on the common base.
		if implementation && ast.IsHeritageClause(n) {
			for _, elem := range n.AsHeritageClause().Types.Nodes {
				receiver(ast.GetHeritageClauseElementName(elem))
			}
		}
		if ast.IsClassLike(n) {
			if base := ast.GetClassExtendsHeritageElement(n); base != nil {
				bases = append(bases, base.Expression())
				if id := n.Name(); id != nil && ast.IsIdentifier(id) {
					origins[id.Text()] = append(origins[id.Text()], base.Expression())
				}
			}
		}
		if member != "" {
			switch n.Kind {
			case ast.KindVariableDeclaration, ast.KindParameter, ast.KindPropertyDeclaration, ast.KindPropertySignature:
				if id := n.Name(); id != nil && ast.IsIdentifier(id) {
					origins[id.Text()] = append(origins[id.Text()], n.Type(), n.Initializer())
					if !implementation && ast.IsParameterDeclaration(n) && n.Type() == nil {
						origins[id.Text()] = append(origins[id.Text()], n)
					}
				}
			case ast.KindPropertyAccessExpression:
				if id := n.Name(); id != nil && ast.IsIdentifier(id) && id.Text() == member {
					receiver(n.Expression())
				}
			case ast.KindMethodDeclaration:
				if id := n.Name(); id != nil && ast.IsIdentifier(id) && id.Text() == member {
					inherited = true
				}
			}
		}
		return n.ForEachChild(visit)
	}
	f.ForEachChild(visit)
	for i := 0; i < len(queue) && ctx.Err() == nil; i++ {
		for _, source := range origins[queue[i]] {
			receiver(source)
		}
	}
	if inherited {
		for _, base := range bases {
			receiver(base)
		}
	}
	// Keep ordinary receiver imports in their original order. The host may
	// consider secondary contexts if the checked graph ran out of room.
	direct := len(queue)
	for i, j := direct, 0; j < len(callbacks) && ctx.Err() == nil; j++ {
		receiver(callbacks[j])
		for ; i < len(queue); i++ {
			for _, source := range origins[queue[i]] {
				receiver(source)
			}
		}
	}
	if len(wanted) == 0 || ctx.Err() != nil {
		return nil, nil
	}
	f.ForEachChild(func(n *ast.Node) bool {
		if !ast.IsImportDeclaration(n) {
			return false
		}
		d := n.AsImportDeclaration()
		if d.ImportClause == nil || !ast.IsStringLiteral(d.ModuleSpecifier) {
			return false
		}
		secondary := false
		var mentions ast.Visitor
		mentions = func(child *ast.Node) bool {
			if ast.IsIdentifier(child) {
				rank := wanted[child.Text()]
				if rank > 0 && rank <= direct {
					return true
				}
				secondary = secondary || rank > direct
			}
			return child.ForEachChild(mentions)
		}
		if d.ImportClause.ForEachChild(mentions) {
			names = append(names, d.ModuleSpecifier.Text())
		} else if secondary {
			contextual = append(contextual, d.ModuleSpecifier.Text())
		}
		return false
	})
	return names, contextual
}
