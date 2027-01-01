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
	if strings.Contains(file.Text(), "module.exports") && soundSyntax(file) {
		if strings.Contains(file.Text(), "module.exports.") {
			binder.BindSourceFile(file)
			exposeClassAliases(file.AsNode().Symbol())
		}
		exposeObjectClasses(file)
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

// An export assignment of an object gives its properties value types only.
// JSDoc needs the class symbol in the module's type namespace as well.
// Accept only the last, unconditional assignment and direct local classes.
func exposeObjectClasses(file *ast.SourceFile) {
	statements := file.Statements.Nodes
	if len(statements) == 0 || !ast.IsExpressionStatement(statements[len(statements)-1]) {
		return
	}
	stmt := statements[len(statements)-1].AsExpressionStatement().Expression
	if !ast.IsBinaryExpression(stmt) {
		return
	}
	x := stmt.AsBinaryExpression()
	if x.OperatorToken.Kind != ast.KindEqualsToken || !ast.IsModuleExportsAccessExpression(x.Left) || !ast.IsObjectLiteralExpression(x.Right) {
		return
	}
	var facts commonJSFacts
	facts.inspectCommonJS(file)
	module := file.AsNode().Symbol()
	if facts.dynamic || module == nil || len(module.Exports) != 1 || localSymbol(x.Left.Expression()) != nil {
		return
	}
	export := module.Exports[ast.InternalSymbolNameExportEquals]
	if export == nil || len(export.Declarations) != 1 || export.Declarations[0] != stmt {
		return
	}
	members := map[string]*ast.Symbol{}
	for _, prop := range x.Right.AsObjectLiteralExpression().Properties.Nodes {
		key := prop.Name()
		if key == nil || !ast.IsIdentifier(key) || key.Text() == "__proto__" {
			return
		}
		if _, duplicate := members[key.Text()]; duplicate {
			return
		}
		members[key.Text()] = nil
		value := key
		if ast.IsPropertyAssignment(prop) {
			value = prop.Initializer()
		} else if !ast.IsShorthandPropertyAssignment(prop) {
			continue
		}
		if !ast.IsIdentifier(value) || key.Text() != value.Text() {
			continue
		}
		owner := localSymbol(value)
		if owner != nil && len(owner.Declarations) == 1 && ast.IsClassDeclaration(owner.Declarations[0]) &&
			ast.IsSourceFile(owner.Declarations[0].Parent) && !facts.changed(owner, "") {
			members[key.Text()] = owner
		}
	}
	for name, class := range members {
		if class != nil && export.Exports[name] == nil {
			ast.GetExports(export)[name] = class
			export.Flags |= ast.SymbolFlagsNamespaceModule
		}
	}
}
