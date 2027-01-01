package tsbridge

import (
	"context"
	"slices"

	"github.com/microsoft/typescript-go/internal/ast"
	"github.com/microsoft/typescript-go/internal/astnav"
	"github.com/microsoft/typescript-go/internal/checker"
	"github.com/microsoft/typescript-go/internal/compiler"
	"github.com/microsoft/typescript-go/internal/ls/lsconv"
	"github.com/microsoft/typescript-go/internal/spanmap"
)

// A namespace qualifier may refer to several blocks even when the lexical
// index has no value binding. Avoid building projects for ordinary names.
func MayMergeAt(path, text string, offset int) (ok bool) {
	defer func() {
		if recover() != nil {
			ok = false
		}
	}()
	n := astnav.GetTouchingPropertyName(parseBuffer(path, text), offset)
	if n == nil || n.Parent == nil || !ast.IsIdentifier(n) {
		return false
	}
	switch n.Parent.Kind {
	case ast.KindTypeReference, ast.KindQualifiedName, ast.KindImportSpecifier, ast.KindModuleDeclaration:
		return true
	case ast.KindPropertyAccessExpression:
		return n.Parent.Expression() == n
	}
	return false
}

func resolvedNavigationSymbol(c *checker.Checker, id *ast.Node) *ast.Symbol {
	s := c.GetSymbolAtLocation(id)
	if s != nil && s.Flags&ast.SymbolFlagsAlias != 0 {
		s = c.GetAliasedSymbol(s)
	}
	if s == nil || c.IsUnknownSymbol(s) {
		return nil
	}
	return s
}

// Merge only declarations the checker assigned to the same symbol.
// A same-spelled export in a different module does not qualify.
func mergedSites(ctx context.Context, prog *compiler.Program, f *ast.SourceFile, id *ast.Node, host memberHost, files *FileSet) []Site {
	c, done := prog.GetTypeCheckerForFile(ctx, f)
	defer done()
	s := resolvedNavigationSymbol(c, id)
	if s == nil || len(s.Declarations) < 2 {
		return nil
	}
	conv := host.Converters()
	var sites []Site
	for _, d := range s.Declarations {
		if ctx.Err() != nil || d == nil || d.Name() == nil || !ast.IsIdentifier(d.Name()) {
			return nil
		}
		if !ast.IsInterfaceDeclaration(d) && !ast.IsModuleDeclaration(d) {
			return nil
		}
		src := ast.GetSourceFileOfNode(d)
		if !files.Contains(src.FileName()) || len(src.Diagnostics()) != 0 {
			return nil
		}
		sites = append(sites, memberSite(conv, src, d.Name()))
	}
	return sites
}

// A combined signature of a union may point at just the first branch.
// Ask the checker for each narrowed constituent's property. If a member is
// overloaded, leave signature selection to the normal definition path.
func unionSites(ctx context.Context, prog *compiler.Program, f *ast.SourceFile, id *ast.Node, host memberHost, files *FileSet) []Site {
	// A non-call property read already returns the complete symbol from
	// ProvideDefinition. Only a call can narrow this to one signature.
	if !ast.IsPropertyAccessExpression(id.Parent) || id.Parent.Name() != id || !ast.IsCallOrNewExpressionTarget(id, true, true) {
		return nil
	}
	c, done := prog.GetTypeCheckerForFile(ctx, f)
	defer done()
	member := c.GetSymbolAtLocation(id)
	if member == nil || len(member.Declarations) < 2 {
		return nil
	}
	receiver := c.GetTypeAtLocation(id.Parent.Expression())
	if receiver == nil || !receiver.IsUnion() {
		return nil
	}
	conv := host.Converters()
	var sites []Site
	for _, part := range receiver.Types() {
		if ctx.Err() != nil {
			return nil
		}
		prop := c.GetPropertyOfType(part, id.Text())
		if prop == nil || len(prop.Declarations) != 1 {
			return nil
		}
		d := prop.Declarations[0]
		if d == nil || !slices.Contains(member.Declarations, d) || !isMember(d.Name()) || d.Name().Text() != id.Text() {
			return nil
		}
		src := ast.GetSourceFileOfNode(d)
		if !files.Contains(src.FileName()) || len(src.Diagnostics()) != 0 {
			return nil
		}
		site := memberSite(conv, src, d.Name())
		if !slices.Contains(sites, site) {
			sites = append(sites, site)
		}
	}
	if len(sites) < 2 {
		return nil
	}
	return sites
}

// Anchors identify the same checked symbol in every bounded implementation
// search. Leave unions and accidental multi-symbol matches in the first graph.
func implementationTarget(ctx context.Context, prog *compiler.Program, f *ast.SourceFile, id *ast.Node, host memberHost) Site {
	c, done := prog.GetTypeCheckerForFile(ctx, f)
	defer done()
	s := resolvedNavigationSymbol(c, id)
	if s == nil || len(s.Declarations) == 0 {
		return Site{}
	}
	first := s.Declarations[0]
	if first == nil || first.Parent == nil {
		return Site{}
	}
	for _, d := range s.Declarations {
		if d == nil || d.Parent != first.Parent || d.Name() == nil || !ast.IsIdentifier(d.Name()) {
			return Site{}
		}
		if !isMember(d.Name()) && !ast.IsClassDeclaration(d) && !ast.IsInterfaceDeclaration(d) {
			return Site{}
		}
	}
	return memberSite(host.Converters(), ast.GetSourceFileOfNode(first), first.Name())
}

// The implementation search can include a renamed import while following
// its uses. Keep the implementing class or member, never the import token.
func importOrExportAlias(host memberHost, f *ast.SourceFile, at Position) bool {
	positions := lsconv.FromLSPPositionForSourceFile(host.Converters(), f, at, spanmap.FeatureImplementation)
	if len(positions) != 1 {
		return true
	}
	id := astnav.GetTouchingPropertyName(f, int(positions[0].Position))
	if id == nil || id.Parent == nil {
		return true
	}
	switch id.Parent.Kind {
	case ast.KindImportSpecifier, ast.KindImportClause, ast.KindNamespaceImport, ast.KindImportEqualsDeclaration, ast.KindExportSpecifier:
		return true
	}
	return false
}
