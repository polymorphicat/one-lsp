package tsbridge

import (
	"strings"

	"github.com/microsoft/typescript-go/internal/ast"
	"github.com/microsoft/typescript-go/internal/binder"
)

// These symbols are transient. They disambiguate a real module operation
// from a local function, variable or parameter with the same spelling.
type commonJSFacts struct {
	writes   map[*ast.Symbol]bool
	detached bool
}

func localSymbol(id *ast.Node) *ast.Symbol {
	for n := id.Parent; n != nil; n = n.Parent {
		if sym := n.Locals()[id.Text()]; sym != nil && sym.Flags&ast.SymbolFlagsModuleExports == 0 {
			return sym
		}
	}
	return nil
}

func (w *walker) inspectCommonJS(file *ast.SourceFile) {
	if !strings.Contains(w.src, "require") && !strings.Contains(w.src, "exports") {
		return
	}
	binder.BindSourceFile(file)
	var visit ast.Visitor
	visit = func(n *ast.Node) bool {
		if !ast.IsIdentifier(n) {
			return n.ForEachChild(visit)
		}
		if ast.IsAssignmentTarget(n) {
			if sym := localSymbol(n); sym != nil {
				if w.writes == nil {
					w.writes = map[*ast.Symbol]bool{}
				}
				w.writes[sym] = true
			}
		}
		return false
	}
	file.ForEachChild(visit)
}

func (w *walker) require(n *ast.Node) bool {
	v := n.AsVariableDeclaration().Initializer
	if v == nil || !ast.IsRequireCall(v, true) {
		return false
	}
	c := v.AsCallExpression()
	if localSymbol(c.Expression) != nil {
		return false
	}
	mod := w.module(c.Arguments.Nodes[0])
	if !strings.HasPrefix(mod, "./") && !strings.HasPrefix(mod, "../") {
		return false
	}
	switch n.Name().Kind {
	case ast.KindIdentifier:
		if w.writes[localSymbol(n.Name())] {
			return false
		}
		w.Import(w.token(n.Name()), Token{}, mod, "", w.hoist(n))
	case ast.KindObjectBindingPattern:
		for _, part := range n.Name().AsBindingPattern().Elements.Nodes {
			p := part.AsBindingElement()
			if p.DotDotDotToken != nil || p.Initializer != nil || !ast.IsIdentifier(part.Name()) ||
				(p.PropertyName != nil && !ast.IsIdentifier(p.PropertyName)) || w.writes[localSymbol(part.Name())] {
				// Rest objects and fallback expressions do not alias a
				// specific exported name. Preserve their own local scopes.
				w.visit(part)
				continue
			}
			id, remote := w.token(part.Name()), w.token(p.PropertyName)
			w.Import(id, remote, mod, bindingName(id, remote), w.hoist(n))
		}
	default:
		return false
	}
	return true
}

func (w *walker) commonJS(x *ast.BinaryExpression) {
	if x.OperatorToken.Kind != ast.KindEqualsToken {
		return
	}
	if ast.IsIdentifier(x.Left) && x.Left.Text() == "exports" {
		w.detached = true
		return
	}
	if !ast.IsPropertyAccessExpression(x.Left) {
		return
	}
	left := x.Left.AsPropertyAccessExpression()
	base := left.Expression
	if ast.IsIdentifier(base) && base.Text() == "module" && left.Name().Text() == "exports" && localSymbol(base) == nil {
		// Replacing module.exports invalidates old property bindings. Later
		// writes via exports still target the original object.
		w.ClearExports()
		w.detached = true
		if ast.IsObjectLiteralExpression(x.Right) {
			w.exportObject(x.Right.AsObjectLiteralExpression())
		} else {
			w.exportValue(w.token(left.Name()), x.Right, "")
		}
		return
	}
	if ast.IsIdentifier(base) && base.Text() == "exports" && !w.detached && localSymbol(base) == nil ||
		ast.IsPropertyAccessExpression(base) && base.Name().Text() == "exports" && ast.IsIdentifier(base.Expression()) &&
			base.Expression().Text() == "module" && localSymbol(base.Expression()) == nil {
		id := w.token(left.Name())
		w.exportValue(id, x.Right, id.Text)
	}
}

func (w *walker) exportValue(id Token, value *ast.Node, name string) {
	if ast.IsIdentifier(value) {
		if name == "" {
			id = Token{}
		}
		w.Export(id, Token{}, "", w.token(value).Text)
		return
	}
	kind := 13
	if ast.IsClassExpression(value) {
		kind = 5
	} else if ast.IsFunctionExpressionOrArrowFunction(value) || ast.IsMethodDeclaration(value) {
		kind = 12
	}
	if name == "" {
		if kind == 13 {
			return
		}
		if value.Name() != nil {
			id = w.token(value.Name())
		}
	}
	w.ExportValue(id, kind, name)
}

func (w *walker) exportObject(object *ast.ObjectLiteralExpression) {
	for _, p := range object.Properties.Nodes {
		if p.Name() == nil || !ast.IsIdentifier(p.Name()) {
			// Computed names and spreads may replace prior entries.
			w.ClearExports()
			continue
		}
		key := w.token(p.Name())
		switch p.Kind {
		case ast.KindShorthandPropertyAssignment:
			w.Export(Token{Text: key.Text}, Token{}, "", key.Text)
		case ast.KindPropertyAssignment:
			w.exportValue(key, p.AsPropertyAssignment().Initializer, key.Text)
		case ast.KindMethodDeclaration:
			w.ExportValue(key, 12, key.Text)
		}
	}
}
