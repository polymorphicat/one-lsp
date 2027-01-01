package tsbridge

import (
	"context"
	"slices"

	"github.com/microsoft/typescript-go/internal/ast"
	"github.com/microsoft/typescript-go/internal/checker"
	"github.com/microsoft/typescript-go/internal/compiler"
)

// At a call or declaration, the return type is useful only if it has a declaration.
// A primitive result falls back to the callable, and overloads point at
// their implementation or their final signature in an ambient interface.
func callTypeSites(ctx context.Context, prog *compiler.Program, f *ast.SourceFile, id *ast.Node, host memberHost, files *FileSet) ([]Site, bool) {
	declared := ast.IsDeclarationName(id) && (ast.IsFunctionLike(id.Parent) || ast.IsVariableDeclaration(id.Parent))
	if !declared && !ast.IsCallOrNewExpressionTarget(id, true, true) {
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
	if ast.IsNewExpressionTarget(id, true, true) {
		// Type definition follows the class's own constructor body. An
		// implicit constructor leaves the class as the service's target.
		class := typ.Symbol()
		if class == nil || class.Flags&ast.SymbolFlagsClass == 0 {
			return nil, false
		}
		ctor := class.Members[ast.InternalSymbolNameConstructor]
		if ctor == nil {
			return nil, false
		}
		return checkedDeclarationSites(ctx, host, files, signatureDeclarations(ctor))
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
	return checkedDeclarationSites(ctx, host, files, ds)
}

func checkedDeclarationSites(ctx context.Context, host memberHost, files *FileSet, ds []*ast.Node) ([]Site, bool) {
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
		if symbol := part.Symbol(); symbol != nil {
			ds = append(ds, signatureDeclarations(symbol)...)
		}
	}
	return ds
}

func signatureDeclarations(symbol *ast.Symbol) []*ast.Node {
	var bodies []*ast.Node
	var last *ast.Node
	for _, d := range symbol.Declarations {
		if ast.IsFunctionLike(d) {
			last = d
			if d.Body() != nil {
				bodies = append(bodies, d)
			}
		}
	}
	if last == nil {
		return symbol.Declarations
	}
	if len(bodies) == 0 {
		return []*ast.Node{last}
	}
	return bodies
}
