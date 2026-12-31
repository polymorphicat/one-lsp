package tsbridge

import (
	"strings"

	"github.com/microsoft/typescript-go/internal/ast"
	"github.com/microsoft/typescript-go/internal/binder"
	"github.com/microsoft/typescript-go/internal/core"
)

// Adjust only freshly parsed workspace files, before the program or any
// session-local cache sees them. Never mutate a shared compiler dependency.
func javascriptSource(file *ast.SourceFile) *ast.SourceFile {
	if file == nil || file.ScriptKind != core.ScriptKindJS && file.ScriptKind != core.ScriptKindJSX {
		return file
	}
	file = withClosureCallbacks(file)
	if strings.Contains(file.Text(), "module.exports.") && soundSyntax(file) {
		binder.BindSourceFile(file)
		exposeClassAliases(file.AsNode().Symbol())
	}
	return file
}

// The binder puts module.exports.Item = Item on the file symbol. If the
// default export is a class, JSDoc import("./lib").Item instead searches
// that class's exports. Reuse the exact assignment alias after a unique,
// unconditional class or const export, never an unrelated same-named local.
func exposeClassAliases(module *ast.Symbol) {
	if module == nil {
		return
	}
	export := module.Exports[ast.InternalSymbolNameExportEquals]
	value := directJSExport(export)
	if value == nil || !ast.IsModuleExportsAccessExpression(value.Left) || localSymbol(value.Left.Expression()) != nil {
		return
	}
	owner := localSymbol(value.Right)
	if !ast.IsClassDeclaration(owner.Declarations[0]) {
		return
	}
	// A local @typedef turns the export assignment itself into a namespace.
	// In that case the checker looks there instead of on the class symbol.
	if export.Flags&ast.SymbolFlagsModule != 0 {
		owner = export
	}
	for name, alias := range module.Exports {
		if owner.Exports[name] != nil {
			continue
		}
		x := directJSExport(alias)
		if x == nil || x.Left.Pos() < value.Right.End() || !ast.IsPropertyAccessExpression(x.Left) ||
			!ast.IsModuleExportsAccessExpression(x.Left.Expression()) || x.Left.Name().Text() != name {
			continue
		}
		ast.GetExports(owner)[name] = alias
	}
}

func directJSExport(symbol *ast.Symbol) *ast.BinaryExpression {
	if symbol == nil || symbol.Flags&ast.SymbolFlagsAlias == 0 || len(symbol.Declarations) != 1 {
		return nil
	}
	d := symbol.Declarations[0]
	if !ast.IsBinaryExpression(d) || !ast.IsExpressionStatement(d.Parent) || !ast.IsSourceFile(d.Parent.Parent) {
		return nil
	}
	x := d.AsBinaryExpression()
	if x.OperatorToken.Kind != ast.KindEqualsToken || !ast.IsIdentifier(x.Right) {
		return nil
	}
	rhs := localSymbol(x.Right)
	if rhs == nil || len(rhs.Declarations) != 1 {
		return nil
	}
	if ast.IsClassDeclaration(rhs.Declarations[0]) || constInitializer(rhs) != nil {
		return x
	}
	return nil
}
