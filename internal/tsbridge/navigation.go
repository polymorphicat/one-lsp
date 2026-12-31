package tsbridge

import (
	"strings"

	"github.com/microsoft/typescript-go/internal/ast"
	"github.com/microsoft/typescript-go/internal/core"
	"github.com/microsoft/typescript-go/internal/parser"
	"github.com/microsoft/typescript-go/internal/scanner"
)

// Token is valid only while visiting the source. Its text aliases the input.
type Token struct {
	Text       string
	Start, End int
}

// Bindings accepts source-local facts only. No compiler node, source file or
// host is retained by the navigation index.
type Bindings interface {
	Enter()
	Leave()
	Declare(id Token, kind int, export string)
	Use(id Token, name, member string)
	Module(id Token, spec string)
	Import(id, original Token, spec, name string)
	Export(id, original Token, spec, name string)
}

type walker struct {
	Bindings
	src   string
	js    bool
	depth int
}

// VisitBindings parses a single file with the same in-process parser as the
// checker. Incomplete syntax uses the existing error-tolerant tree and its
// diagnostics. The caller must discard any emitted facts on failure.
func VisitBindings(path, src string, out Bindings) (ok bool) {
	defer func() {
		if recover() != nil {
			ok = false
		}
	}()
	kind := core.GetScriptKindFromFileName(path)
	f := parser.ParseSourceFile(ast.SourceFileParseOptions{FileName: path}, src, kind)
	if len(f.Diagnostics()) != 0 || len(f.JSDiagnostics()) != 0 {
		return false
	}
	w := walker{Bindings: out, src: src, js: kind == core.ScriptKindJS || kind == core.ScriptKindJSX}
	f.ForEachChild(w.visit)
	return true
}

func (w *walker) token(n *ast.Node) Token {
	if n == nil {
		return Token{}
	}
	start, end := scanner.SkipTrivia(w.src, n.Pos()), n.End()
	return Token{w.src[start:end], start, end}
}

func (w *walker) declare(n *ast.Node, kind int) {
	if n.Name() == nil || n.Name().Kind != ast.KindIdentifier {
		return
	}
	id := w.token(n.Name())
	export := ""
	if w.depth == 0 {
		flags := ast.GetCombinedModifierFlags(n)
		if flags&ast.ModifierFlagsExport != 0 {
			export = id.Text
		}
		if flags&ast.ModifierFlagsDefault != 0 {
			export = "default"
		}
	}
	w.Declare(id, kind, export)
}

func (w *walker) visit(n *ast.Node) bool {
	nested := false
	switch n.Kind {
	case ast.KindImportDeclaration:
		w.imports(n.AsImportDeclaration())
		return false
	case ast.KindExportDeclaration:
		w.exports(n.AsExportDeclaration())
		return false
	case ast.KindExportAssignment:
		x := n.AsExportAssignment()
		if !x.IsExportEquals && x.Expression.Kind == ast.KindIdentifier {
			w.Export(Token{Text: "default"}, Token{}, "", w.token(x.Expression).Text)
		}
	case ast.KindFunctionDeclaration:
		w.declare(n, 12)
		nested = true
	case ast.KindInterfaceDeclaration, ast.KindTypeAliasDeclaration:
		w.declare(n, 11)
	case ast.KindEnumDeclaration:
		w.declare(n, 10)
	case ast.KindClassDeclaration:
		w.declare(n, 5)
	case ast.KindVariableDeclaration:
		if w.js && w.require(n) {
			return false
		}
		w.declare(n, 13)
	case ast.KindBindingElement, ast.KindParameter:
		w.declare(n, 13)
	case ast.KindBlock, ast.KindForStatement, ast.KindForInStatement, ast.KindForOfStatement,
		ast.KindCatchClause, ast.KindMethodDeclaration, ast.KindFunctionExpression, ast.KindArrowFunction,
		ast.KindConstructor, ast.KindSetAccessor, ast.KindGetAccessor, ast.KindMethodSignature, ast.KindFunctionType,
		ast.KindModuleBlock, ast.KindIndexSignature, ast.KindConstructSignature, ast.KindCallSignature, ast.KindConstructorType:
		nested = true
	case ast.KindBinaryExpression:
		if w.js && w.depth == 0 {
			w.commonJS(n.AsBinaryExpression())
		}
	case ast.KindPropertyAccessExpression:
		return w.member(n.AsPropertyAccessExpression().Expression, n.Name())
	case ast.KindQualifiedName:
		q := n.AsQualifiedName()
		return w.member(q.Left, q.Right)
	case ast.KindIdentifier:
		switch n.Parent.Kind {
		case ast.KindPropertyAssignment, ast.KindPropertyDeclaration, ast.KindPropertySignature, ast.KindMethodDeclaration,
			ast.KindMethodSignature, ast.KindGetAccessor, ast.KindSetAccessor, ast.KindEnumMember, ast.KindJsxAttribute:
			if n.Parent.Name() == n {
				return false
			}
		case ast.KindBindingElement:
			if n.Parent.AsBindingElement().PropertyName == n {
				return false
			}
		}
		id := w.token(n)
		w.Use(id, id.Text, "")
		return false
	}
	if nested {
		w.Enter()
		w.depth++
	}
	n.ForEachChild(w.visit)
	if nested {
		w.Leave()
		w.depth--
	}
	return false
}

func (w *walker) member(left, right *ast.Node) bool {
	if left.Kind != ast.KindIdentifier {
		return w.visit(left)
	}
	obj, prop := w.token(left), w.token(right)
	w.Use(obj, obj.Text, "")
	w.Use(prop, obj.Text, prop.Text)
	return false
}

func (w *walker) module(n *ast.Node) string {
	if n == nil || n.Kind != ast.KindStringLiteral {
		return ""
	}
	id := w.token(n)
	spec := strings.Trim(id.Text, "'\"")
	if strings.HasPrefix(spec, "./") || strings.HasPrefix(spec, "../") {
		w.Module(id, spec)
	}
	return spec
}

func bindingName(id, original Token) string {
	if original.Text != "" {
		return original.Text
	}
	return id.Text
}

func (w *walker) imports(d *ast.ImportDeclaration) {
	mod := w.module(d.ModuleSpecifier)
	if d.ImportClause == nil || mod == "" {
		return
	}
	c := d.ImportClause.AsImportClause()
	if c.Name() != nil {
		w.Import(w.token(c.Name()), Token{}, mod, "default")
	}
	if c.NamedBindings == nil {
		return
	}
	if c.NamedBindings.Kind == ast.KindNamespaceImport {
		w.Import(w.token(c.NamedBindings.Name()), Token{}, mod, "*")
		return
	}
	for _, imp := range c.NamedBindings.AsNamedImports().Elements.Nodes {
		id, remote := w.token(imp.Name()), w.token(imp.AsImportSpecifier().PropertyName)
		w.Import(id, remote, mod, bindingName(id, remote))
	}
}

func (w *walker) exports(d *ast.ExportDeclaration) {
	mod := w.module(d.ModuleSpecifier)
	if d.ExportClause == nil || d.ExportClause.Kind != ast.KindNamedExports {
		return
	}
	for _, exp := range d.ExportClause.AsNamedExports().Elements.Nodes {
		id, remote := w.token(exp.Name()), w.token(exp.AsExportSpecifier().PropertyName)
		w.Export(id, remote, mod, bindingName(id, remote))
	}
}

func (w *walker) require(n *ast.Node) bool {
	v := n.AsVariableDeclaration().Initializer
	if v == nil || v.Kind != ast.KindCallExpression {
		return false
	}
	c := v.AsCallExpression()
	if c.Expression.Kind != ast.KindIdentifier || c.Expression.Text() != "require" || len(c.Arguments.Nodes) != 1 {
		return false
	}
	mod := w.module(c.Arguments.Nodes[0])
	if !strings.HasPrefix(mod, "./") && !strings.HasPrefix(mod, "../") {
		return false
	}
	switch n.Name().Kind {
	case ast.KindIdentifier:
		w.Import(w.token(n.Name()), Token{}, mod, "")
	case ast.KindObjectBindingPattern:
		for _, part := range n.Name().AsBindingPattern().Elements.Nodes {
			if part.AsBindingElement().DotDotDotToken != nil {
				continue
			}
			id, remote := w.token(part.Name()), w.token(part.AsBindingElement().PropertyName)
			w.Import(id, remote, mod, bindingName(id, remote))
		}
	}
	return true
}

func (w *walker) commonJS(x *ast.BinaryExpression) {
	if x.OperatorToken.Kind != ast.KindEqualsToken || x.Left.Kind != ast.KindPropertyAccessExpression {
		return
	}
	left := x.Left.AsPropertyAccessExpression()
	id := w.token(left.Name())
	moduleExport := false
	switch w.token(left.Expression).Text {
	case "module":
		if id.Text != "exports" {
			return
		}
		moduleExport = true
	case "exports", "module.exports":
	default:
		return
	}
	r := x.Right
	switch r.Kind {
	case ast.KindIdentifier:
		if moduleExport {
			id = Token{Text: "default"}
		}
		w.Export(id, Token{}, "", w.token(r).Text)
	case ast.KindFunctionExpression, ast.KindArrowFunction:
		export := id.Text
		if moduleExport {
			export = "default"
			if r.Name() != nil {
				id = w.token(r.Name())
			}
		}
		w.Declare(id, 12, export)
		if !moduleExport || r.Name() == nil {
			w.Use(id, id.Text, "")
		}
	case ast.KindObjectLiteralExpression:
		if !moduleExport {
			return
		}
		for _, p := range r.AsObjectLiteralExpression().Properties.Nodes {
			switch p.Kind {
			case ast.KindShorthandPropertyAssignment:
				name := w.token(p.Name()).Text
				w.Export(Token{Text: name}, Token{}, "", name)
			case ast.KindPropertyAssignment:
				if v := p.AsPropertyAssignment().Initializer; v.Kind == ast.KindIdentifier {
					w.Export(w.token(p.Name()), Token{}, "", w.token(v).Text)
				}
			}
		}
	}
}
