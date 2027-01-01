package tsbridge

import (
	"context"
	"strings"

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
func (files javascriptBindings) memberName(c *checker.Checker, n *ast.Node, accessors bool) *ast.Node {
	if n == nil || n.Parent == nil || !ast.IsIdentifier(n) {
		return nil
	}
	symbol := c.GetSymbolAtLocation(n)
	if symbol == nil || len(symbol.Declarations) == 0 {
		return nil
	}
	d := symbol.Declarations[0]
	accessor := accessors && ast.IsAccessor(d) && ast.IsClassLike(d.Parent)
	if len(symbol.Declarations) != 1 {
		if !accessor || len(symbol.Declarations) != 2 {
			return nil
		}
		other := symbol.Declarations[1]
		if !ast.IsAccessor(other) || other.Parent != d.Parent || other.Kind == d.Kind {
			return nil
		}
	}
	if !isMember(n) && !(accessor && ast.IsAccessor(n.Parent)) {
		return files.destructuredStaticMethod(c, n, d)
	}
	if ast.IsPropertyAccessExpression(n.Parent) {
		receiver := n.Parent.Expression()
		t := c.GetTypeAtLocation(receiver)
		if t.Flags()&checker.TypeFlagsAnyOrUnknown != 0 || c.GetPropertyOfType(c.GetNonNullableType(t), n.Text()) == nil {
			return nil
		}
		if files.invalidRequire(receiver, n.Text()) {
			return nil
		}
	}
	if ast.IsBinaryExpression(d) {
		return staticAssignment(n, d)
	}
	id := d.Name()
	if id == nil || !ast.IsIdentifier(id) || !isMember(id) && !accessor || ast.IsPropertyAccessExpression(d) || n.Text() != id.Text() {
		return nil
	}
	return id
}

// A direct property import (const T = require("./m").T) binds a value
// instead of a type alias. For an unresolved @param {T}, require the checked
// constructor and the module's static class export to identify the same class.
func (files javascriptBindings) jsdocPropertyTarget(c *checker.Checker, node *ast.Node) *ast.Node {
	receiver, key := node, ""
	if ast.IsPropertyAccessExpression(node.Parent) && node.Parent.Name() == node {
		receiver, key = node.Parent.Expression(), node.Text()
	}
	if !ast.IsIdentifier(receiver) || !ast.IsInJSFile(receiver) {
		return nil
	}
	id := receiver
	if !ast.IsTypeReferenceNode(receiver.Parent) {
		s := localSymbol(receiver)
		if s == nil || len(s.Declarations) != 1 || !ast.IsParameterDeclaration(s.Declarations[0]) || c.GetSymbolAtLocation(receiver) != s {
			return nil
		}
		param := s.Declarations[0]
		if param.Type() == nil || !ast.IsTypeReferenceNode(param.Type()) {
			return nil
		}
		id = param.Type().AsTypeReferenceNode().TypeName
	}
	if !ast.IsIdentifier(id) {
		return nil
	}
	init := constInitializer(localSymbol(id))
	if init == nil || !ast.IsPropertyAccessExpression(init) || !ast.IsRequireCall(init.Expression(), true) ||
		files.invalidRequire(receiver, key) || c.GetTypeAtLocation(receiver).Flags()&checker.TypeFlagsAnyOrUnknown == 0 {
		return nil
	}
	spec := init.Expression().Arguments()[0].Text()
	if !strings.HasPrefix(spec, "./") && !strings.HasPrefix(spec, "../") {
		return nil
	}
	class := c.GetTypeAtLocation(init).Symbol()
	if !objectClassExport(class, init.Name().Text()) {
		return nil
	}
	if key == "" {
		return class.ValueDeclaration.Name()
	}
	method := c.GetPropertyOfType(c.GetDeclaredTypeOfSymbol(class), key)
	if method == nil || len(method.Declarations) != 1 || method.Declarations[0].Parent != class.ValueDeclaration {
		return nil
	}
	name := method.Declarations[0].Name()
	if !jsInstanceMethod(name) || !ast.IsIdentifier(name) || name.Text() != key {
		return nil
	}
	return name
}

func objectClassExport(class *ast.Symbol, key string) bool {
	if class == nil || class.ValueDeclaration == nil || !ast.IsClassDeclaration(class.ValueDeclaration) ||
		class.ValueDeclaration.Name() == nil || class.Name != key {
		return false
	}
	module := ast.GetSourceFileOfNode(class.ValueDeclaration).AsNode().Symbol()
	if module == nil {
		return false
	}
	export := module.Exports[ast.InternalSymbolNameExportEquals]
	return export != nil && export.Exports[key] == class
}

// The left side of @param {NS.Item} denotes the required module. A
// checked export on the right distinguishes it from a class or local value.
func jsdocNamespaceSite(ctx context.Context, prog *compiler.Program, file *ast.SourceFile, node *ast.Node, files *FileSet) ([]Site, bool) {
	c, done := prog.GetTypeCheckerForFile(ctx, file)
	defer done()
	init := constInitializer(localSymbol(node))
	right := node.Parent.AsQualifiedName().Right
	if init == nil || !ast.IsRequireCall(init, true) {
		return nil, false
	}
	if (javascriptBindings{}).invalidRequire(node, right.Text()) {
		return nil, true
	}
	spec := init.Arguments()[0].Text()
	if !strings.HasPrefix(spec, "./") && !strings.HasPrefix(spec, "../") {
		return nil, true
	}
	class := c.GetSymbolAtLocation(right)
	if !objectClassExport(class, right.Text()) {
		return nil, true
	}
	target := ast.GetSourceFileOfNode(class.ValueDeclaration)
	if !files.Contains(target.FileName()) || !soundSyntax(target) || !soundSyntax(file) {
		return nil, true
	}
	return []Site{{Path: target.FileName()}}, true
}

// The service misses uses of the same unresolved @param type. Check only
// the current bounded caller graph, comparing declaration identity.
func (files javascriptBindings) jsdocPropertyUses(ctx context.Context, c *checker.Checker, prog *compiler.Program, inputs *FileSet, name *ast.Node, emit func(*ast.SourceFile, *ast.Node)) {
	class := name.Parent.Parent.Symbol()
	if class == nil || !objectClassExport(class, class.Name) {
		return
	}
	for _, file := range prog.SourceFiles() {
		if ctx.Err() != nil {
			return
		}
		if !inputs.Contains(file.FileName()) || !strings.Contains(file.Text(), "@param") ||
			!strings.Contains(file.Text(), "require") || !strings.Contains(file.Text(), name.Text()) || !soundSyntax(file) {
			continue
		}
		var visit ast.Visitor
		visit = func(n *ast.Node) bool {
			if ctx.Err() != nil {
				return true
			}
			if ast.IsPropertyAccessExpression(n) && n.Name().Text() == name.Text() && files.jsdocPropertyTarget(c, n.Name()) == name {
				emit(file, n.Name())
			}
			return n.ForEachChild(visit)
		}
		file.ForEachChild(visit)
	}
}

// The checker recognizes the spelling require even when it is a parameter.
// Follow the receiver, including new C() and local aliases, to its declaration.
func (files javascriptBindings) invalidRequire(n *ast.Node, member string) bool {
	var chain [32]*ast.Symbol
	var imported string
	for i := range chain {
		n = ast.SkipParentheses(n)
		switch {
		case ast.IsRequireCall(n, false):
			return !ast.IsRequireCall(n, true) || localSymbol(n.Expression()) != nil ||
				files.changedRequire(ast.GetSourceFileOfNode(n), chain[:i], n.Arguments()[0].Text(), member, imported)
		case ast.IsNewExpression(n), ast.IsAccessExpression(n), ast.IsCallExpression(n):
			if ast.IsPropertyAccessExpression(n) && ast.IsRequireCall(n.Expression(), true) {
				imported = n.Name().Text()
			}
			n = n.Expression()
		case ast.IsQualifiedName(n):
			imported = n.AsQualifiedName().Right.Text()
			n = n.AsQualifiedName().Left
		case ast.IsIdentifier(n):
			s := localSymbol(n)
			chain[i] = s
			if s == nil || len(s.Declarations) != 1 {
				return false
			}
			d := s.Declarations[0]
			root := ast.GetRootDeclaration(d)
			// The parser puts a JSDoc type on its matching parameter.
			// Follow this binding before accepting a module-backed receiver.
			if ast.IsParameterDeclaration(root) && root.Type() != nil && ast.IsTypeReferenceNode(root.Type()) {
				n = root.Type().AsTypeReferenceNode().TypeName
				continue
			}
			if !ast.IsVariableDeclaration(root) || root.Initializer() == nil {
				return false
			}
			if ast.IsVariableDeclarationInitializedToBareOrAccessedRequire(root) &&
				ast.GetCombinedNodeFlags(root)&ast.NodeFlagsConst == 0 {
				return true
			}
			if ast.IsBindingElement(d) && ast.IsIdentifier(d.PropertyNameOrName()) {
				imported = d.PropertyNameOrName().Text()
			}
			n = root.Initializer()
		default:
			return false
		}
	}
	return true
}

// Share the write scan among references in one request, never across edits.
func (files javascriptBindings) changedRequire(file *ast.SourceFile, chain []*ast.Symbol, spec, member, imported string) bool {
	facts, ok := files[file]
	if !ok {
		facts.inspectCommonJS(file)
		files[file] = facts
	}
	for _, s := range chain {
		if facts.changed(s, member) {
			return true
		}
	}
	return facts.reboundRequire || facts.changedModule(spec, member) || imported != "" && facts.changedModule(spec, imported)
}

// A checker can retain the original method after deletes or prototype writes.
func replacedJSMember(file *ast.SourceFile, name *ast.Node) bool {
	end, fixed := commonJSPreamble(file)
	var visit ast.Visitor
	visit = func(n *ast.Node) bool {
		if n.End() <= end {
			return false
		}
		obj := mutatedObject(n)
		return unstableExport(n, obj, fixed) || overwritesMethod(n, obj, name.Parent) || n.ForEachChild(visit)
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
	key := mutationKey(n)
	return key == "" || key == decl.Name().Text()
}

// A destructured CommonJS name can refer to a static class method. The
// definition must be the selected method, not the local import or its module.
func (files javascriptBindings) destructuredStaticMethod(c *checker.Checker, n, d *ast.Node) *ast.Node {
	if !ast.IsCallExpression(n.Parent) || n.Parent.Expression() != n || !ast.IsBindingElement(d) ||
		!ast.IsVariableDeclarationInitializedToRequire(d) || files.invalidRequire(n, n.Text()) {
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

func memberSite(conv *lsconv.Converters, file *ast.SourceFile, n *ast.Node) Site {
	start, _ := conv.ToLSPPosition(file, core.TextPos(scanner.SkipTrivia(file.Text(), n.Pos())))
	end, _ := conv.ToLSPPosition(file, core.TextPos(n.End()))
	return Site{file.FileName(), Range{Start: start, End: end}}
}

// The service can stop at the destructuring pattern of a required class.
// Follow direct calls only when the checker resolves their signature to
// the same static method, including through the CommonJS mutation checks.
func (files javascriptBindings) staticCalls(ctx context.Context, c *checker.Checker, file *ast.SourceFile, name *ast.Node, emit func(*ast.Node)) {
	var visit ast.Visitor
	visit = func(n *ast.Node) bool {
		if ctx.Err() != nil {
			return true
		}
		if ast.IsCallExpression(n) {
			callee := n.Expression()
			if ast.IsIdentifier(callee) && callee.Text() == name.Text() && files.memberName(c, callee, false) == name {
				emit(callee)
			}
		}
		return n.ForEachChild(visit)
	}
	file.ForEachChild(visit)
}

// For a CommonJS object export the definition service may return the
// property key. The checked constructor type identifies the class itself,
// even when its selected constructor was inherited from an ancestor.
func jsConstructorSites(ctx context.Context, prog *compiler.Program, file *ast.SourceFile, id *ast.Node, host memberHost, files *FileSet) []Site {
	if !ast.IsNewExpressionTarget(id, true, true) {
		return nil
	}
	c, done := prog.GetTypeCheckerForFile(ctx, file)
	defer done()
	expr := ast.FindAncestor(id, ast.IsNewExpression)
	if expr == nil || (javascriptBindings{}).invalidRequire(expr.Expression(), "") {
		return nil
	}
	typ := c.GetTypeAtLocation(expr.Expression())
	if typ == nil || typ.Symbol() == nil {
		return nil
	}
	class := typ.Symbol().ValueDeclaration
	if class == nil || !ast.IsClassLike(class) || class.Name() == nil {
		return nil
	}
	sig := c.GetResolvedSignature(expr)
	if sig == nil || sig.Declaration() == nil || !ast.IsConstructorDeclaration(sig.Declaration()) {
		return nil
	}
	sites, _ := checkedDeclarationSites(ctx, host, files, []*ast.Node{class, sig.Declaration()})
	return sites
}

func jsInstanceMethod(name *ast.Node) bool {
	return name != nil && name.Parent != nil && ast.IsMethodDeclaration(name.Parent) &&
		!ast.IsStatic(name.Parent) && ast.IsClassLike(name.Parent.Parent)
}

// An override refers to its base method. Compare actual declarations along
// the checked extends chain. Classes merely sharing a grandparent without
// this member, or two modules exporting a class of the same name, stay apart.
func jsMethodOrigin(c *checker.Checker, name *ast.Node) *ast.Node {
	current := name
	for depth := 0; depth < 32; depth++ {
		class := current.Parent.Parent
		if class.Symbol() == nil || ast.GetClassExtendsHeritageElement(class) == nil {
			return current
		}
		if invalidSuperRequire(ast.GetSourceFileOfNode(current), current) {
			return name
		}
		bases := c.GetBaseTypes(c.GetDeclaredTypeOfSymbol(class.Symbol()))
		if len(bases) != 1 {
			return current
		}
		member := c.GetPropertyOfType(bases[0], name.Text())
		if member == nil || len(member.Declarations) != 1 {
			return current
		}
		id := member.Declarations[0].Name()
		if !jsInstanceMethod(id) || !ast.IsIdentifier(id) || id.Text() != name.Text() {
			return current
		}
		current = id
	}
	return name
}

func javascriptNavigation(ctx context.Context, prog *compiler.Program, service *ls.LanguageService, host memberHost, doc lsproto.TextDocumentIdentifier, file *ast.SourceFile, node *ast.Node, files *FileSet, q MemberQuery) (MemberResult, bool) {
	var out MemberResult
	c, done := prog.GetTypeCheckerForFile(ctx, file)
	bindings := javascriptBindings{}
	name := bindings.memberName(c, node, q.Method == "textDocument/definition")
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
		if ast.IsAccessor(name.Parent) {
			out.Sites, _ = checkedDeclarationSites(ctx, host, files, name.Parent.Symbol().Declarations)
			return out, len(out.Sites) > 0
		}
		out.Sites = []Site{memberSite(conv, target, name)}
		return out, true
	}
	if q.Method != "textDocument/references" {
		return out, false
	}
	out.ReferenceTarget = memberSite(conv, target, name)
	// Query the checked static method, not just the file-local require alias.
	if !isMember(node) {
		doc.Uri = lsconv.FileNameToDocumentURI(target.FileName())
		q.At = memberSite(conv, target, name).Range.Start
	}
	method := jsInstanceMethod(name)
	reply, err := service.ProvideReferences(ctx, &lsproto.ReferenceParams{TextDocument: doc, Position: q.At, Context: &lsproto.ReferenceContext{IncludeDeclaration: q.IncludeDeclaration || method}}, nil)
	if err != nil || reply.Locations == nil {
		return out, false
	}
	c, done = prog.GetTypeCheckerForFile(ctx, file)
	defer done()
	var origin *ast.Node
	if method {
		origin = jsMethodOrigin(c, name)
	}
	related := map[*ast.Node]bool{}
	expanded := map[*ast.SourceFile]bool{}
	seen := map[Site]bool{}
	add := func(site Site) {
		if !seen[site] {
			out.Sites = append(out.Sites, site)
			seen[site] = true
		}
	}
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
		if !q.IncludeDeclaration && other == name {
			continue
		}
		candidate := bindings.memberName(c, other, false)
		if method && candidate != name && jsInstanceMethod(candidate) {
			if _, checked := related[candidate]; !checked {
				related[candidate] = jsMethodOrigin(c, candidate) == origin &&
					!replacedJSMember(ast.GetSourceFileOfNode(candidate), candidate)
			}
		}
		if candidate == name || related[candidate] {
			add(Site{path, loc.Range})
		} else if other != nil && other.Parent != nil && ast.IsBindingElement(other.Parent) &&
			ast.IsMethodDeclaration(name.Parent) && ast.IsStatic(name.Parent) && !expanded[f] {
			expanded[f] = true
			bindings.staticCalls(ctx, c, f, name, func(call *ast.Node) {
				add(memberSite(conv, f, call))
			})
		}
	}
	if method {
		bindings.jsdocPropertyUses(ctx, c, prog, files, name, func(f *ast.SourceFile, alias *ast.Node) {
			add(memberSite(conv, f, alias))
		})
	}
	return out, len(out.Sites) != 0
}
