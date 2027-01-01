package tsbridge

import (
	"context"

	"github.com/microsoft/typescript-go/internal/ast"
	"github.com/microsoft/typescript-go/internal/compiler"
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
type ReceiverImports func(name, member string) []string

// Inspect classes after loading configuration and ambient declarations.
// Reuse these source files only when the compiler asks for exactly the
// same parse options and content. This cache lives for one batch.
func prepareReferenceImports(ctx context.Context, opts compiler.ProgramOptions, reserve func(ReceiverImports), implementation bool) compiler.CompilerHost {
	files := map[ast.SourceFileParseOptions]*ast.SourceFile{}
	reserve(func(name, member string) []string {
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
		return receiverImports(ctx, f, member, implementation)
	})
	return reuseHost{opts.Host, files}
}

// Imported classes and receiver annotations can be several edges from the
// target. Names here only order the candidate dependencies. The language
// service still resolves overloads, aliases, shadowing and control flow.
func receiverImports(ctx context.Context, f *ast.SourceFile, member string, implementation bool) (names []string) {
	origins := map[string][]*ast.Node{}
	wanted := map[string]bool{}
	inherited := member == ""
	var queue []string
	want := func(n *ast.Node) {
		if n != nil && ast.IsIdentifier(n) && !wanted[n.Text()] {
			wanted[n.Text()] = true
			queue = append(queue, n.Text())
		}
	}
	receiver := func(n *ast.Node) {
		for n != nil {
			switch n.Kind {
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
	if len(wanted) == 0 || ctx.Err() != nil {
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
			return ast.IsIdentifier(child) && wanted[child.Text()] || child.ForEachChild(mentions)
		}
		if d.ImportClause.ForEachChild(mentions) {
			names = append(names, d.ModuleSpecifier.Text())
		}
		return false
	})
	return names
}
