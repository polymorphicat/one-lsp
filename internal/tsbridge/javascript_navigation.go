package tsbridge

import (
	"context"

	"github.com/microsoft/typescript-go/internal/ast"
	"github.com/microsoft/typescript-go/internal/astnav"
	"github.com/microsoft/typescript-go/internal/checker"
	"github.com/microsoft/typescript-go/internal/compiler"
	"github.com/microsoft/typescript-go/internal/core"
	"github.com/microsoft/typescript-go/internal/ls"
	"github.com/microsoft/typescript-go/internal/ls/lsconv"
	"github.com/microsoft/typescript-go/internal/lsp/lsproto"
	"github.com/microsoft/typescript-go/internal/scanner"
	"github.com/microsoft/typescript-go/internal/spanmap"
)

// A JS property can be synthesized from an assignment or merged across
// unrelated objects. Only navigate to a single concrete member. The lexical
// index already handled module aliases and their property accesses.
func javascriptDeclaration(c *checker.Checker, n *ast.Node) *ast.Node {
	if !isMember(n) {
		return nil
	}
	if ast.IsPropertyAccessExpression(n.Parent) {
		receiver := n.Parent.Expression()
		if c.GetTypeAtLocation(receiver).Flags()&checker.TypeFlagsAnyOrUnknown != 0 {
			return nil
		}
		if ast.IsIdentifier(receiver) {
			if s := c.GetSymbolAtLocation(receiver); s != nil && s.ValueDeclaration != nil && ast.IsVariableDeclarationInitializedToRequire(s.ValueDeclaration) {
				return nil
			}
		}
	}
	symbol := c.GetSymbolAtLocation(n)
	if symbol == nil || len(symbol.Declarations) != 1 {
		return nil
	}
	d := symbol.Declarations[0]
	if !isMember(d.Name()) || ast.IsPropertyAccessExpression(d) || n.Text() != d.Name().Text() {
		return nil
	}
	return d
}

func javascriptNavigation(ctx context.Context, prog *compiler.Program, service *ls.LanguageService, host memberHost, doc lsproto.TextDocumentIdentifier, file *ast.SourceFile, node *ast.Node, files *FileSet, q MemberQuery) (MemberResult, bool) {
	var out MemberResult
	c, done := prog.GetTypeCheckerForFile(ctx, file)
	decl := javascriptDeclaration(c, node)
	done()
	if decl == nil || ctx.Err() != nil {
		return out, false
	}
	name := decl.Name()
	target := ast.GetSourceFileOfNode(name)
	if !files.Contains(target.FileName()) || len(target.Diagnostics()) != 0 || len(file.Diagnostics()) != 0 {
		return out, false
	}
	q.Cache.remember(file.FileName(), prog.SourceFiles())
	conv := host.Converters()
	if q.Method == "textDocument/definition" {
		start, _ := conv.ToLSPPosition(target, core.TextPos(scanner.SkipTrivia(target.Text(), name.Pos())))
		end, _ := conv.ToLSPPosition(target, core.TextPos(name.End()))
		out.Sites = []Site{{target.FileName(), Range{Start: start, End: end}}}
		return out, true
	}
	if q.Method != "textDocument/references" {
		return out, false
	}
	reply, err := service.ProvideReferences(ctx, &lsproto.ReferenceParams{TextDocument: doc, Position: q.At, Context: &lsproto.ReferenceContext{IncludeDeclaration: q.IncludeDeclaration}}, nil)
	if err != nil || reply.Locations == nil {
		return out, false
	}
	c, done = prog.GetTypeCheckerForFile(ctx, file)
	defer done()
	for _, loc := range *reply.Locations {
		path := loc.Uri.FileName()
		f := prog.GetSourceFile(path)
		if f == nil || !files.Contains(path) || len(f.Diagnostics()) != 0 {
			continue
		}
		pos := lsconv.FromLSPPositionForSourceFile(conv, f, loc.Range.Start, spanmap.FeatureReferences)
		if len(pos) != 1 || !pos[0].Fidelity.IsExact() {
			continue
		}
		other := astnav.GetTouchingPropertyName(f, int(pos[0].Position))
		if javascriptDeclaration(c, other) == decl {
			out.Sites = append(out.Sites, Site{path, loc.Range})
		}
	}
	return out, len(out.Sites) != 0
}
