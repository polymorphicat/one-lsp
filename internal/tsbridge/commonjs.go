package tsbridge

import (
	"strings"

	"github.com/microsoft/typescript-go/internal/ast"
	"github.com/microsoft/typescript-go/internal/binder"
)

// These symbols are transient. They disambiguate a real module operation
// from a local function, variable or parameter with the same spelling.
type commonJSFacts struct {
	writes         map[jsWrite]bool
	detached       bool
	dynamic        bool
	reboundRequire bool
}

// An empty name represents a reassigned binding or a write of unknown scope.
type jsWrite struct {
	symbol *ast.Symbol
	member string
}

func (w *commonJSFacts) changed(s *ast.Symbol, member string) bool {
	return w.writes[jsWrite{symbol: s}] || member != "" && w.writes[jsWrite{s, member}]
}

func localSymbol(id *ast.Node) *ast.Symbol {
	for n := id.Parent; n != nil; n = n.Parent {
		if sym := n.Locals()[id.Text()]; sym != nil && sym.Flags&ast.SymbolFlagsModuleExports == 0 {
			return sym
		}
	}
	return nil
}

func (w *commonJSFacts) inspectCommonJS(file *ast.SourceFile) {
	if !strings.Contains(file.Text(), "require") && !strings.Contains(file.Text(), "exports") {
		return
	}
	binder.BindSourceFile(file)
	var visit ast.Visitor
	visit = func(n *ast.Node) bool {
		obj := mutatedObject(n)
		if unstableExport(n, obj) {
			w.dynamic = true
		}
		if ast.IsIdentifier(n) && ast.IsAssignmentTarget(n) {
			obj = n
			if n.Text() == "require" && localSymbol(n) == nil {
				w.reboundRequire = true
			}
			if n.Text() == "module" && localSymbol(n) == nil {
				w.dynamic = true
			}
		} else if obj != nil && ast.IsPropertyAccessExpression(obj) && obj.Name().Text() == "prototype" {
			obj = obj.Expression()
		}
		if obj != nil {
			w.markWrite(obj, mutationKey(n))
		}
		return n.ForEachChild(visit)
	}
	file.ForEachChild(visit)
}

// A write through const alias = api can invalidate a property on api.
func (w *commonJSFacts) markWrite(obj *ast.Node, key string) {
	for obj != nil && ast.IsIdentifier(obj) {
		sym := localSymbol(obj)
		if sym == nil || w.changed(sym, key) {
			return
		}
		if w.writes == nil {
			w.writes = map[jsWrite]bool{}
		}
		w.writes[jsWrite{sym, key}] = true
		obj = constInitializer(sym)
	}
}

func constInitializer(s *ast.Symbol) *ast.Node {
	if s == nil || len(s.Declarations) != 1 {
		return nil
	}
	d := s.Declarations[0]
	if !ast.IsVariableDeclaration(d) || !ast.IsIdentifier(d.Name()) || ast.GetCombinedNodeFlags(d)&ast.NodeFlagsConst == 0 {
		return nil
	}
	return d.Initializer()
}

// Preserve a local alias's own declaration. Only an access via that alias
// follows the verified CommonJS import to a property in another module.
func (w *walker) requireAlias(n *ast.Node, member string) string {
	for depth := 0; depth < 32 && !w.reboundRequire; depth++ {
		sym := localSymbol(n)
		init := constInitializer(sym)
		if init == nil || w.changed(sym, member) {
			break
		}
		if ast.IsIdentifier(init) {
			n = init
			continue
		}
		if depth > 0 && ast.IsRequireCall(init, true) && localSymbol(init.Expression()) == nil {
			spec := strings.Trim(w.token(init.Arguments()[0]).Text, "'\"")
			if strings.HasPrefix(spec, "./") || strings.HasPrefix(spec, "../") {
				return spec
			}
		}
		break
	}
	return ""
}

// Keep a binding only if we can account for every direct write. Calls to
// unknown functions and writes through arbitrary aliases are not evaluated.
func mutatedObject(n *ast.Node) *ast.Node {
	if ast.IsAccessExpression(n) && (ast.IsAssignmentTarget(n) || ast.IsDeleteExpression(n.Parent)) {
		return ast.SkipParentheses(n.Expression())
	}
	if !ast.IsCallExpression(n) || !ast.IsPropertyAccessExpression(n.Expression()) || len(n.Arguments()) == 0 {
		return nil
	}
	fn := n.Expression()
	if !ast.IsIdentifier(fn.Expression()) {
		return nil
	}
	switch fn.Expression().Text() + "." + fn.Name().Text() {
	case "Object.assign", "Object.defineProperty", "Object.defineProperties",
		"Reflect.set", "Reflect.deleteProperty", "Reflect.defineProperty":
		return ast.SkipParentheses(n.Arguments()[0])
	}
	return nil
}

// A known assignment to x.id cannot replace x.addGroup. Computed keys,
// wholesale prototype replacement and bulk operations remain ambiguous.
func mutationKey(n *ast.Node) string {
	switch {
	case ast.IsCallExpression(n):
		method := n.Expression().Name().Text()
		if method == "assign" || method == "defineProperties" || len(n.Arguments()) < 2 {
			return ""
		}
		key := ast.SkipParentheses(n.Arguments()[1])
		if ast.IsStringLiteralLike(key) && key.Text() != "prototype" {
			return key.Text()
		}
	case ast.IsAccessExpression(n):
		if key := ast.GetElementOrPropertyAccessName(n); key != nil && key.Text() != "prototype" {
			return key.Text()
		}
	}
	return ""
}

func commonJSObject(n *ast.Node) bool {
	return ast.IsIdentifier(n) && n.Text() == "exports" && localSymbol(n) == nil ||
		ast.IsModuleExportsAccessExpression(n) && localSymbol(n.Expression()) == nil
}

// A conditional, deletion, computed key, or mutating call can invalidate
// otherwise valid export facts. Only direct top-level writes are modeled.
func unstableExport(n, obj *ast.Node) bool {
	if obj == nil {
		if !ast.IsIdentifier(n) || n.Text() != "exports" || !ast.IsAssignmentTarget(n) || !commonJSObject(n) {
			return false
		}
	} else if !commonJSObject(obj) && !commonJSObject(n) {
		return false
	}
	assign := n.Parent
	return ast.IsElementAccessExpression(n) || ast.IsCallExpression(n) ||
		!ast.IsBinaryExpression(assign) || assign.AsBinaryExpression().OperatorToken.Kind != ast.KindEqualsToken ||
		!ast.IsExpressionStatement(assign.Parent) || !ast.IsSourceFile(assign.Parent.Parent)
}

func (w *walker) require(n *ast.Node) bool {
	v := n.AsVariableDeclaration().Initializer
	if w.reboundRequire || v == nil || !ast.IsRequireCall(v, true) {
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
		if w.changed(localSymbol(n.Name()), "") {
			return false
		}
		w.Import(w.token(n.Name()), Token{}, mod, "", w.hoist(n))
	case ast.KindObjectBindingPattern:
		for _, part := range n.Name().AsBindingPattern().Elements.Nodes {
			p := part.AsBindingElement()
			if p.DotDotDotToken != nil || p.Initializer != nil || !ast.IsIdentifier(part.Name()) ||
				(p.PropertyName != nil && !ast.IsIdentifier(p.PropertyName)) || w.changed(localSymbol(part.Name()), "") {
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
	if w.dynamic || x.OperatorToken.Kind != ast.KindEqualsToken {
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
	if commonJSObject(base) && (!ast.IsIdentifier(base) || !w.detached) {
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
