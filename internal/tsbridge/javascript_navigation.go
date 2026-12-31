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

type javascriptBindings map[*ast.SourceFile]commonJSFacts

// A JS property can be synthesized from an assignment or merged across
// unrelated objects. Only navigate to a single concrete member. The lexical
// index already handled module aliases and their property accesses.
func (files javascriptBindings) memberName(c *checker.Checker, n *ast.Node) *ast.Node {
	if n == nil || n.Parent == nil || !ast.IsIdentifier(n) {
		return nil
	}
	symbol := c.GetSymbolAtLocation(n)
	if symbol == nil || len(symbol.Declarations) != 1 {
		return nil
	}
	d := symbol.Declarations[0]
	if !isMember(n) {
		return files.destructuredStaticMethod(c, n, d)
	}
	if ast.IsPropertyAccessExpression(n.Parent) {
		receiver := n.Parent.Expression()
		t := c.GetTypeAtLocation(receiver)
		if t.Flags()&checker.TypeFlagsAnyOrUnknown != 0 || c.GetPropertyOfType(c.GetNonNullableType(t), n.Text()) == nil {
			return nil
		}
		if files.invalidRequire(receiver) {
			return nil
		}
	}
	if ast.IsBinaryExpression(d) {
		return staticAssignment(n, d)
	}
	if !isMember(d.Name()) || ast.IsPropertyAccessExpression(d) || n.Text() != d.Name().Text() {
		return nil
	}
	return d.Name()
}

// The checker recognizes the spelling require even when it is a parameter.
// Follow the receiver, including new C() and local aliases, to its declaration.
func (files javascriptBindings) invalidRequire(n *ast.Node) bool {
	var chain [32]*ast.Symbol
	for i := range chain {
		n = ast.SkipParentheses(n)
		switch {
		case ast.IsRequireCall(n, false):
			return !ast.IsRequireCall(n, true) || localSymbol(n.Expression()) != nil ||
				files.changedRequire(ast.GetSourceFileOfNode(n), chain[:i])
		case ast.IsNewExpression(n), ast.IsAccessExpression(n), ast.IsCallExpression(n):
			n = n.Expression()
		case ast.IsIdentifier(n):
			s := localSymbol(n)
			chain[i] = s
			if s == nil || len(s.Declarations) != 1 {
				return false
			}
			root := ast.GetRootDeclaration(s.Declarations[0])
			if !ast.IsVariableDeclaration(root) || root.Initializer() == nil {
				return false
			}
			if ast.IsVariableDeclarationInitializedToBareOrAccessedRequire(root) &&
				ast.GetCombinedNodeFlags(root)&ast.NodeFlagsConst == 0 {
				return true
			}
			n = root.Initializer()
		default:
			return false
		}
	}
	return true
}

// Share the write scan among references in one request, never across edits.
func (files javascriptBindings) changedRequire(file *ast.SourceFile, chain []*ast.Symbol) bool {
	facts, ok := files[file]
	if !ok {
		facts.inspectCommonJS(file)
		files[file] = facts
	}
	for _, s := range chain {
		if facts.writes[s] {
			return true
		}
	}
	return facts.reboundRequire
}

// A checker can retain the original method after deletes or prototype writes.
func replacedJSMember(file *ast.SourceFile, name *ast.Node) bool {
	var visit ast.Visitor
	visit = func(n *ast.Node) bool {
		obj := mutatedObject(n)
		return unstableExport(n, obj) || overwritesMethod(n, obj, name.Parent) || n.ForEachChild(visit)
	}
	return file.ForEachChild(visit)
}

func overwritesMethod(n, obj, decl *ast.Node) bool {
	if obj == nil || !ast.IsMethodDeclaration(decl) || !ast.IsClassDeclaration(decl.Parent) {
		return false
	}
	if !ast.IsStatic(decl) {
		if !ast.IsPropertyAccessExpression(obj) || obj.Name().Text() != "prototype" {
			return false
		}
		obj = obj.Expression()
	}
	owner := decl.Parent.Symbol()
	local := owner != nil && ast.IsIdentifier(obj) && localSymbol(obj) == owner
	if !local && !(ast.IsStatic(decl) && commonJSObject(obj)) {
		return false
	}
	// Object.defineProperty can name a different method on the same
	// prototype. Unknown keys and bulk writes remain ambiguous.
	var key *ast.Node
	if ast.IsCallExpression(n) {
		method := n.Expression().Name().Text()
		if method == "assign" || method == "defineProperties" || len(n.Arguments()) < 2 {
			return true
		}
		key = ast.SkipParentheses(n.Arguments()[1])
		if !ast.IsStringLiteralLike(key) {
			return true
		}
	} else {
		key = ast.GetElementOrPropertyAccessName(n)
	}
	return key == nil || key.Text() == decl.Name().Text()
}

// A destructured CommonJS name can refer to a static class method. The
// definition must be the selected method, not the local import or its module.
func (files javascriptBindings) destructuredStaticMethod(c *checker.Checker, n, d *ast.Node) *ast.Node {
	if !ast.IsCallExpression(n.Parent) || n.Parent.Expression() != n || !ast.IsBindingElement(d) ||
		!ast.IsVariableDeclarationInitializedToRequire(d) || files.invalidRequire(n) {
		return nil
	}
	sig := c.GetResolvedSignature(n.Parent)
	if sig == nil || sig.Declaration() == nil {
		return nil
	}
	decl := sig.Declaration()
	if !ast.IsMethodDeclaration(decl) || !ast.IsStatic(decl) || !ast.IsIdentifier(decl.Name()) || decl.Name().Text() != n.Text() {
		return nil
	}
	return decl.Name()
}

// Class.foo = ... is a static declaration. An arbitrary write to an object,
// including exports.foo, is not proof of a stable member.
func staticAssignment(n, d *ast.Node) *ast.Node {
	x := d.AsBinaryExpression()
	if x.OperatorToken.Kind != ast.KindEqualsToken || !ast.IsPropertyAccessExpression(x.Left) ||
		!ast.IsExpressionStatement(d.Parent) || !ast.IsSourceFile(d.Parent.Parent) {
		return nil
	}
	left := x.Left.AsPropertyAccessExpression()
	if !ast.IsIdentifier(left.Expression) || left.Name().Text() != n.Text() {
		return nil
	}
	owner := localSymbol(left.Expression)
	if owner == nil || len(owner.Declarations) != 1 || !ast.IsClassDeclaration(owner.Declarations[0]) {
		return nil
	}
	return left.Name()
}

func javascriptNavigation(ctx context.Context, prog *compiler.Program, service *ls.LanguageService, host memberHost, doc lsproto.TextDocumentIdentifier, file *ast.SourceFile, node *ast.Node, files *FileSet, q MemberQuery) (MemberResult, bool) {
	var out MemberResult
	c, done := prog.GetTypeCheckerForFile(ctx, file)
	bindings := javascriptBindings{}
	name := bindings.memberName(c, node)
	done()
	if name == nil || ctx.Err() != nil {
		return out, false
	}
	target := ast.GetSourceFileOfNode(name)
	if !files.Contains(target.FileName()) || !soundSyntax(target) || !soundSyntax(file) || replacedJSMember(target, name) {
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
		if f == nil || !files.Contains(path) || !soundSyntax(f) {
			continue
		}
		pos := lsconv.FromLSPPositionForSourceFile(conv, f, loc.Range.Start, spanmap.FeatureReferences)
		if len(pos) != 1 || !pos[0].Fidelity.IsExact() {
			continue
		}
		other := astnav.GetTouchingPropertyName(f, int(pos[0].Position))
		if bindings.memberName(c, other) == name {
			out.Sites = append(out.Sites, Site{path, loc.Range})
		}
	}
	return out, len(out.Sites) != 0
}
