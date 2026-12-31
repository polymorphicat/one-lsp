package tsbridge

import (
	"context"

	"github.com/microsoft/typescript-go/internal/ast"
	"github.com/microsoft/typescript-go/internal/compiler"
	"github.com/microsoft/typescript-go/internal/tspath"
)

// BaseImports identifies direct imports used in class heritage clauses.
// This is a scheduling hint only. The checker resolves the actual base type.
type BaseImports func(name string) []string

// Inspect classes after loading configuration and ambient declarations.
// Reuse these source files only when the compiler asks for exactly the
// same parse options and content. This cache lives for one batch.
func prepareReferenceImports(ctx context.Context, opts compiler.ProgramOptions, reserve func(BaseImports)) compiler.CompilerHost {
	files := map[ast.SourceFileParseOptions]*ast.SourceFile{}
	reserve(func(name string) []string {
		if ctx.Err() != nil {
			return nil
		}
		options := ast.SourceFileParseOptions{
			FileName: name, Path: tspath.Path(name),
			ExternalModuleIndicatorOptions: ast.GetExternalModuleIndicatorOptions(name, opts.Config.CompilerOptions(), ast.SourceFileMetaData{}),
		}
		f := opts.Host.GetSourceFile(options)
		if f == nil {
			return nil
		}
		files[options] = f
		return classImports(ctx, f)
	})
	return reuseHost{opts.Host, files}
}

func classImports(ctx context.Context, f *ast.SourceFile) (names []string) {
	bases := map[string]bool{}
	var visit ast.Visitor
	visit = func(n *ast.Node) bool {
		if ctx.Err() != nil {
			return true
		}
		if ast.IsClassLike(n) {
			if base := ast.GetClassExtendsHeritageElement(n); base != nil {
				if id := ast.GetLeftmostAccessExpression(base.Expression()); ast.IsIdentifier(id) {
					bases[id.Text()] = true
				}
			}
		}
		return n.ForEachChild(visit)
	}
	f.ForEachChild(visit)
	if len(bases) == 0 || ctx.Err() != nil {
		return nil
	}
	f.ForEachChild(func(n *ast.Node) bool {
		if !ast.IsImportDeclaration(n) {
			return false
		}
		d := n.AsImportDeclaration()
		if d.ImportClause == nil || !ast.IsStringLiteral(d.ModuleSpecifier) {
			return false
		}
		var mentions ast.Visitor
		mentions = func(child *ast.Node) bool {
			return ast.IsIdentifier(child) && bases[child.Text()] || child.ForEachChild(mentions)
		}
		if d.ImportClause.ForEachChild(mentions) {
			names = append(names, d.ModuleSpecifier.Text())
		}
		return false
	})
	return names
}
