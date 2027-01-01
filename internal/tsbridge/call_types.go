package tsbridge

import (
	"context"
	"slices"

	"github.com/microsoft/typescript-go/internal/ast"
	"github.com/microsoft/typescript-go/internal/checker"
	"github.com/microsoft/typescript-go/internal/compiler"
)

// At a call, the return type is useful only if it has a declaration.
// A primitive result falls back to the callable, and overloads point at
// their implementation or their final signature in an ambient interface.
func callTypeSites(ctx context.Context, prog *compiler.Program, f *ast.SourceFile, id *ast.Node, host memberHost, files *FileSet) ([]Site, bool) {
	if !ast.IsCallOrNewExpressionTarget(id, true, true) {
		return nil, false
	}
	c, done := prog.GetTypeCheckerForFile(ctx, f)
	defer done()
	symbol := resolvedNavigationSymbol(c, id)
	if symbol == nil {
		return nil, true
	}
	typ := c.GetTypeOfSymbolAtLocation(symbol, id)
	if typ == nil {
		return nil, true
	}
	signatures := c.GetCallSignatures(typ)
	if len(signatures) == 0 {
		return nil, false
	}
	ds := typeDeclarations(typ)
	assigned := symbol.ValueDeclaration
	inferred := assigned != nil && ast.IsVariableDeclaration(assigned) && typ.Symbol() != nil &&
		assigned.Initializer() == typ.Symbol().ValueDeclaration
	if len(signatures) == 1 && (typ.Symbol() == symbol || inferred) {
		result := c.GetReturnTypeOfSignature(signatures[0])
		if decls := typeDeclarations(result); len(decls) != 0 {
			typ, ds = result, decls
		}
	}
	if len(ds) == 0 {
		return nil, false
	}
	if inner := c.GetFirstTypeArgumentFromKnownType(typ); inner != nil {
		ds = append(typeDeclarations(inner), ds...)
	}
	conv := host.Converters()
	var sites []Site
	for _, d := range ds {
		if ctx.Err() != nil {
			return nil, true
		}
		file := ast.GetSourceFileOfNode(d)
		if !files.Contains(file.FileName()) || len(file.Diagnostics()) != 0 || len(file.JSDiagnostics()) != 0 {
			continue
		}
		name := ast.GetNameOfDeclaration(d)
		if name == nil {
			name = d
		}
		site := memberSite(conv, file, name)
		if !slices.Contains(sites, site) {
			sites = append(sites, site)
		}
	}
	return sites, true
}

func typeDeclarations(t *checker.Type) []*ast.Node {
	var ds []*ast.Node
	for _, part := range t.Distributed() {
		symbol := part.Symbol()
		if symbol == nil {
			continue
		}
		start := len(ds)
		var last *ast.Node
		for _, d := range symbol.Declarations {
			if ast.IsFunctionLike(d) {
				last = d
				if d.Body() != nil {
					ds = append(ds, d)
				}
			}
		}
		if last == nil {
			ds = append(ds, symbol.Declarations...)
		} else if start == len(ds) {
			ds = append(ds, last)
		}
	}
	return ds
}
