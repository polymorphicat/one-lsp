package tsbridge

import (
	"path/filepath"
	"strings"

	"github.com/microsoft/typescript-go/internal/ast"
	"github.com/microsoft/typescript-go/internal/astnav"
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
	Declare(id Token, kind int, export string, up int)
	OutlineMember(container string, id Token, kind int)
	ExportValue(id Token, kind int, name string)
	ClearExports()
	ExportSlot(id Token)
	CommonJSProperty(id Token, exported bool)
	Use(id Token, name, member string)
	Module(id Token, spec string)
	ImportedMember(id Token, spec string)
	Import(id, original Token, spec, name string, up int)
	Export(id, original Token, spec, name string)
	ExportAll(spec string)
	AnonymousDefault(keyword, statement, arrow Token)
}

type walker struct {
	Bindings
	src           string
	js            bool
	depth         int
	functionDepth int
	commonJSFacts
}

// Source-local bindings do not depend on the project checker. Borrow an
// ordinary TypeScript parse only when its path, bytes and script kind match.
// This is a session-thread lookup. Never wait for a pending build or return
// a tree to the persistent lexical index.
func (p *ReferenceProject) bindingSource(path string, src []byte, kind core.ScriptKind) *ast.SourceFile {
	if !p.Usable() || kind != core.ScriptKindTS && kind != core.ScriptKindTSX {
		return nil
	}
	name := filepath.ToSlash(path)
	if !p.files.Contains(name) {
		return nil
	}
	f := p.program.GetSourceFile(name)
	// Forced modules and JSX detection can reparse a bare top-level
	// await. The standalone scanner uses the default module options.
	if f == nil || f.ScriptKind != kind || f.FileName() != name || f.IsDeclarationFile ||
		f.ParseOptions().ExternalModuleIndicatorOptions != (ast.ExternalModuleIndicatorOptions{}) ||
		f.ContentMapper() != "" || f.SpanMap() != nil || f.Text() != string(src) {
		return nil
	}
	return f
}

// VisitBindings also works without a project. Incomplete syntax uses the
// existing recovery path. Discard any emitted facts on failure.
func (p *ReferenceProject) VisitBindings(path string, data []byte, out Bindings) (ok bool) {
	defer func() {
		if recover() != nil {
			ok = false
		}
	}()
	kind := core.GetScriptKindFromFileName(path)
	f := p.bindingSource(path, data, kind)
	if f == nil {
		f = parser.ParseSourceFile(ast.SourceFileParseOptions{FileName: path}, string(data), kind)
	}
	js := kind == core.ScriptKindJS || kind == core.ScriptKindJSX
	if len(f.Diagnostics()) != 0 || len(f.JSDiagnostics()) != 0 {
		if !js || !soundSyntax(f) {
			return false
		}
	}
	w := walker{Bindings: out, src: f.Text(), js: js}
	if w.js {
		w.inspectCommonJS(f)
	}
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
		if w.depth == 0 && n.Name() == nil && (ast.IsFunctionDeclaration(n) || ast.IsClassDeclaration(n)) && ast.GetCombinedModifierFlags(n)&ast.ModifierFlagsDefault != 0 {
			w.anonymousDefault(n, nil)
		}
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
	} else if container := moduleContainer(n); container != "" {
		w.OutlineMember(container, id, kind)
	}
	w.Declare(id, kind, export, w.hoist(n))
}

// A namespace or ambient module is a scope, but its direct declarations
// are searchable. Blocks and function-local declarations stay private.
func moduleContainer(n *ast.Node) string {
	if ast.IsVariableDeclaration(n) && ast.IsVariableDeclarationList(n.Parent) {
		n = n.Parent.Parent
	}
	parent := n.Parent
	if parent == nil || !ast.IsModuleBlock(parent) || !ast.IsModuleDeclaration(parent.Parent) {
		return ""
	}
	name := parent.Parent.Name()
	if name == nil || (!ast.IsIdentifier(name) && !ast.IsStringLiteral(name)) {
		return ""
	}
	return name.Text()
}

// Only direct members of named types belong in workspace search. In
// particular, do not introduce a lexical binding for a method or descend
// into its body, anonymous values, or computed property expressions.
func (w *walker) outlineMembers(n *ast.Node) {
	owner, body := n.Name(), n
	switch n.Kind {
	case ast.KindTypeAliasDeclaration:
		body = n.AsTypeAliasDeclaration().Type
		if !ast.IsTypeLiteralNode(body) {
			return
		}
	case ast.KindObjectLiteralExpression, ast.KindClassExpression:
		if !ast.IsVariableDeclaration(n.Parent) {
			return
		}
		// A directly exported object is a named API. Avoid treating
		// transient values or arguments as module declarations.
		if ast.IsObjectLiteralExpression(n) && ast.GetCombinedModifierFlags(n.Parent)&ast.ModifierFlagsExport == 0 {
			return
		}
		n = n.Parent
		owner = n.Name()
	}
	if owner == nil || !ast.IsIdentifier(owner) || (w.depth != 0 && moduleContainer(n) == "") {
		return
	}
	body.ForEachChild(func(member *ast.Node) bool {
		var kind int
		switch member.Kind {
		case ast.KindMethodDeclaration, ast.KindMethodSignature:
			kind = 6
		case ast.KindGetAccessor, ast.KindSetAccessor, ast.KindPropertySignature,
			ast.KindPropertyAssignment, ast.KindShorthandPropertyAssignment:
			kind = 7
		case ast.KindPropertyDeclaration:
			kind = 8
		case ast.KindEnumMember:
			kind = 22
		default:
			return false
		}
		name := member.Name()
		if name != nil && (ast.IsIdentifier(name) || ast.IsPrivateIdentifier(name)) {
			id := w.token(name)
			id.Text = name.Text() // Search the decoded name, select the source spelling.
			w.OutlineMember(owner.Text(), id, kind)
		}
		return false
	})
}

func (w *walker) anonymousDefault(n, arrow *ast.Node) {
	keyword := astnav.FindChildOfKind(n, ast.KindDefaultKeyword, ast.GetSourceFileOfNode(n))
	if keyword != nil {
		w.AnonymousDefault(w.token(keyword), w.token(n), w.token(arrow))
	}
}

// On a direct invocation TypeScript selects the arrow's call signature.
// Passing the same import as a value selects the whole export statement.
func DirectCall(path, text string, offset int, includeNew bool) (called bool) {
	defer func() {
		if recover() != nil {
			called = false
		}
	}()
	id := astnav.GetTouchingPropertyName(parseBuffer(path, text), offset)
	if id == nil || id.Parent == nil || !ast.IsIdentifier(id) {
		return false
	}
	if ast.IsPropertyAccessExpression(id.Parent) && id.Parent.Name() == id {
		id = id.Parent
	}
	return id.Parent != nil && (ast.IsCallExpression(id.Parent) || includeNew && ast.IsNewExpression(id.Parent)) && id.Parent.Expression() == id
}

// var declarations, including require aliases, belong to the enclosing
// function. let/const, catch variables and parameters keep their own scope.
func (w *walker) hoist(n *ast.Node) int {
	if ast.IsVariableDeclaration(ast.GetRootDeclaration(n)) && !ast.IsBlockOrCatchScoped(n) {
		return w.depth - w.functionDepth
	}
	return 0
}

func (w *walker) visit(n *ast.Node) bool {
	nested := false
	switch n.Kind {
	case ast.KindImportDeclaration:
		w.imports(n.AsImportDeclaration())
		return false
	case ast.KindExportDeclaration:
		if w.depth == 0 {
			w.exports(n.AsExportDeclaration())
		}
		return false
	case ast.KindExportAssignment:
		x := n.AsExportAssignment()
		if w.depth == 0 && !x.IsExportEquals {
			switch x.Expression.Kind {
			case ast.KindIdentifier:
				w.Export(Token{Text: "default"}, Token{}, "", w.token(x.Expression).Text)
			case ast.KindArrowFunction:
				w.anonymousDefault(n, x.Expression)
			case ast.KindObjectLiteralExpression, ast.KindArrayLiteralExpression,
				ast.KindStringLiteral, ast.KindNumericLiteral, ast.KindBigIntLiteral,
				ast.KindTrueKeyword, ast.KindFalseKeyword, ast.KindNullKeyword,
				ast.KindNoSubstitutionTemplateLiteral, ast.KindTemplateExpression:
				w.anonymousDefault(n, nil)
			}
		}
	case ast.KindFunctionDeclaration:
		w.declare(n, 12)
		nested = true
	case ast.KindInterfaceDeclaration, ast.KindTypeAliasDeclaration:
		w.declare(n, 11)
		w.outlineMembers(n)
	case ast.KindEnumDeclaration:
		w.declare(n, 10)
		w.outlineMembers(n)
	case ast.KindClassDeclaration:
		w.declare(n, 5)
		w.outlineMembers(n)
	case ast.KindObjectLiteralExpression:
		w.outlineMembers(n)
	case ast.KindClassExpression:
		w.outlineMembers(n)
		nested = true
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
			if n.End() <= w.preamble {
				// commonJSPreamble accepts only named export slots here.
				w.ExportSlot(w.token(n.AsBinaryExpression().Left.Name()))
			} else {
				w.commonJS(n.AsBinaryExpression())
			}
		}
	case ast.KindPropertyAccessExpression:
		return w.member(n.AsPropertyAccessExpression().Expression, n.Name())
	case ast.KindQualifiedName:
		q := n.AsQualifiedName()
		return w.member(q.Left, q.Right)
	case ast.KindIdentifier:
		if ast.IsJsxTagName(n) && scanner.IsIntrinsicJsxName(n.Text()) {
			return false
		}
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
	previous := w.functionDepth
	if nested {
		w.Enter()
		w.depth++
		if ast.IsFunctionLike(n) {
			w.functionDepth = w.depth
			if w.js {
				w.jsdocParameters(n)
			}
		}
		if ast.IsClassExpression(n) || ast.IsFunctionExpression(n) {
			w.declare(n, 13)
		}
	}
	n.ForEachChild(w.visit)
	if nested {
		w.Leave()
		w.depth--
		w.functionDepth = previous
	}
	return false
}

func (w *walker) member(left, right *ast.Node) bool {
	if left.Kind != ast.KindIdentifier {
		if w.js && ast.IsCallExpression(left) {
			if mod := w.requireCall(left, right.Text()); mod != "" {
				w.ImportedMember(w.token(right), mod)
				return false
			}
		}
		return w.visit(left)
	}
	obj, prop := w.token(left), w.token(right)
	if w.js && ast.IsQualifiedName(left.Parent) && ast.IsTypeReferenceNode(left.Parent.Parent) {
		// A value obtained from a shadowed require cannot supply a type namespace.
		if init := constInitializer(localSymbol(left)); init != nil && ast.IsRequireCall(init, true) && localSymbol(init.Expression()) != nil {
			return false
		}
	}
	w.Use(obj, obj.Text, "")
	if w.js {
		if mod, handled := w.requireAlias(left, prop.Text); handled {
			if mod != "" {
				w.ImportedMember(prop, mod)
			}
			return false
		}
	}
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
		w.Import(w.token(c.Name()), Token{}, mod, "default", 0)
	}
	if c.NamedBindings == nil {
		return
	}
	if c.NamedBindings.Kind == ast.KindNamespaceImport {
		w.Import(w.token(c.NamedBindings.Name()), Token{}, mod, "*", 0)
		return
	}
	for _, imp := range c.NamedBindings.AsNamedImports().Elements.Nodes {
		id, remote := w.token(imp.Name()), w.token(imp.AsImportSpecifier().PropertyName)
		w.Import(id, remote, mod, bindingName(id, remote), 0)
	}
}

func (w *walker) exports(d *ast.ExportDeclaration) {
	mod := w.module(d.ModuleSpecifier)
	if d.ExportClause == nil && mod != "" && !d.IsTypeOnly {
		w.ExportAll(mod)
	}
	if d.ExportClause == nil || d.ExportClause.Kind != ast.KindNamedExports {
		return
	}
	for _, exp := range d.ExportClause.AsNamedExports().Elements.Nodes {
		id, remote := w.token(exp.Name()), w.token(exp.AsExportSpecifier().PropertyName)
		w.Export(id, remote, mod, bindingName(id, remote))
	}
}
