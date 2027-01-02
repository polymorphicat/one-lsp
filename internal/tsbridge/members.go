package tsbridge

import (
	"context"
	"slices"
	"strings"

	"github.com/microsoft/typescript-go/internal/ast"
	"github.com/microsoft/typescript-go/internal/astnav"
	"github.com/microsoft/typescript-go/internal/compiler"
	"github.com/microsoft/typescript-go/internal/core"
	"github.com/microsoft/typescript-go/internal/ls"
	"github.com/microsoft/typescript-go/internal/ls/autoimport"
	"github.com/microsoft/typescript-go/internal/ls/lsconv"
	"github.com/microsoft/typescript-go/internal/ls/lsutil"
	"github.com/microsoft/typescript-go/internal/lsp/lsproto"
	"github.com/microsoft/typescript-go/internal/scanner"
	"github.com/microsoft/typescript-go/internal/sourcemap"
	"github.com/microsoft/typescript-go/internal/spanmap"
	"github.com/microsoft/typescript-go/internal/vfs"
)

// memberHost provides converters for the compiler's language service. Disable
// directory discovery and auto-imports. Only the client's graph is visible.
type memberHost struct {
	vfs.FS
	lines map[string]*lsconv.LSPLineMap
}

func (h memberHost) Converters() *lsconv.Converters {
	return lsconv.NewConverters(lsproto.PositionEncodingKindUTF16, func(name string) *lsconv.LSPLineMap {
		if h.lines[name] == nil {
			text, _ := h.ReadFile(name)
			h.lines[name] = lsconv.ComputeLSPLineStarts(text)
		}
		return h.lines[name]
	})
}

func (h memberHost) GetECMALineInfo(name string) *sourcemap.ECMALineInfo {
	text, ok := h.ReadFile(name)
	if !ok {
		return nil
	}
	return sourcemap.CreateECMALineInfo(text, core.ComputeECMALineStarts(text))
}

func (memberHost) GetPreferences(string) lsutil.UserPreferences {
	return lsutil.UserPreferences{IncludeCompletionsForModuleExports: core.TSFalse}
}
func (memberHost) AutoImportRegistry() *autoimport.Registry { return nil }
func (memberHost) ReadDirectory(string, string, []string, []string, []string, int) []string {
	return nil
}
func (memberHost) GetDirectories(string) []string { return nil }

type Position = lsproto.Position
type Range = lsproto.Range

type MemberQuery struct {
	Cache              *CompletionCache
	ReserveImports     func(ReceiverImports)
	ReferenceName      string
	CollectReceivers   func() bool
	ReceiverCalls      []ReceiverCall
	Method             string
	At                 Position
	Offset             int
	Prefix             string
	Contextual         bool
	MergedDeclaration  bool
	CallableBinding    bool
	JavaScript         bool
	IncludeDeclaration bool
	NewName            string
}

type Site struct {
	Path  string
	Range Range
}

type Candidate struct {
	Label string
	Kind  int
}

type MemberResult struct {
	Name  string
	Range Range
	Items []Candidate
	Sites []Site

	// A unique source declaration can seed a second, bounded caller graph.
	// Never carry a compiler symbol from one program into the next.
	ReferenceTarget Site

	// Implementations of an inherited member are constrained by the
	// receiver at the call site, even in another compiler graph.
	MemberImplementation bool
	KeepReceiver         bool

	// In a typed object literal, the selected method defines that object.
	// Its contextual interface and the other implementations are related
	// sites. Exclude only this declaration after combining caller batches.
	OmitDeclaration Site

	// MemberOrder holds the complete list before prefix ranking, only when
	// typing more of the current property name can reuse the same members.
	MemberOrder []Candidate

	// Preserve only syntax coordinates and import paths across batches.
	MissingReceivers []MissingReceiver
}

// Members is request-local. Never return a node, symbol, or service to the
// caller. A compiler failure cannot leak partial rename results.
func Members(ctx context.Context, roots []string, config string, files *FileSet, read func(string) (string, bool), q MemberQuery) (out MemberResult, ok bool) {
	defer func() {
		if recover() != nil {
			out = MemberResult{}
			ok = false
		}
	}()
	if len(roots) == 0 || ctx.Err() != nil {
		return out, false
	}
	name := roots[0]
	if q.Contextual {
		// Reject ordinary statement blocks and function argument lists
		// before constructing the project or reading any dependencies.
		text, found := read(name)
		if !found || !contextualKey(parseBuffer(name, text), q.Offset-len(q.Prefix)) {
			return out, false
		}
	}
	completing := q.Method == "textDocument/completion"
	options, reason := programOptions(roots, config, q.JavaScript, files, read, completing)
	// Reserve declarations added by the config before a large import tree
	// consumes the file/byte budget. Config discovery itself reads only names.
	for _, decl := range options.Config.FileNames()[len(roots):] {
		if _, found := read(decl); !found || ctx.Err() != nil {
			return out, false
		}
	}
	if q.Cache != nil {
		if !q.JavaScript && q.Method == "textDocument/definition" && files != nil && files.pending.Load() != nil {
			options.Host = preparedHost{options.Host, files}
		}
		options.Host = reuseHost{options.Host, q.Cache.dependencies}
	}
	if q.ReserveImports != nil {
		options.Host = prepareReferenceImports(ctx, options, roots[1:], q)
		if ctx.Err() != nil {
			return out, false
		}
	}
	if q.JavaScript && completing {
		options.Host = javascriptCompletionHost(ctx, name, options)
	}
	prog := compiler.NewProgram(options)
	file := prog.GetSourceFile(name)
	if file == nil || ctx.Err() != nil {
		return out, false
	}
	if q.ReserveImports != nil {
		q.Cache.rememberImports(roots[1:], prog.SourceFiles())
		q.Cache = nil
	}
	if q.Method == "textDocument/rename" || q.Method == "textDocument/references" {
		for _, root := range roots {
			f := prog.GetSourceFile(root)
			if f == nil || (q.NewName != "" && (len(f.Diagnostics()) != 0 || len(f.JSDiagnostics()) != 0)) {
				return out, false
			}
		}
	}
	if q.Method == "textDocument/definition" || q.Method == "textDocument/references" {
		names := q.Method == "textDocument/references" && len(q.ReceiverCalls) == 0
		if !prepareNavigationSources(ctx, prog.SourceFiles(), names) {
			return out, false
		}
	}
	return queryMembers(ctx, prog, file, roots, files, q, reason)
}

func queryMembers(ctx context.Context, prog *compiler.Program, file *ast.SourceFile, roots []string, files *FileSet, q MemberQuery, reason string) (out MemberResult, ok bool) {
	name := roots[0]
	service, host := newLanguageService(prog, name)
	uri := lsconv.FileNameToDocumentURI(name)
	doc := lsproto.TextDocumentIdentifier{Uri: uri}
	if q.Method == "textDocument/completion" {
		out, ok := memberCompletion(ctx, service, uri, file, q)
		if ok && ctx.Err() == nil {
			q.Cache.remember(name, prog.SourceFiles())
		}
		return out, ok
	}
	node := astnav.GetTouchingPropertyName(file, q.Offset)
	extra := q.Method == "textDocument/typeDefinition" || q.Method == "textDocument/implementation"
	if node == nil || node.Parent == nil {
		return out, false
	}
	super := node.Kind == ast.KindSuperKeyword && (extra || q.Method == "textDocument/definition")
	constructor := node.Kind == ast.KindConstructorKeyword && ast.IsConstructorDeclaration(node.Parent) &&
		(q.Method == "textDocument/definition" || q.Method == "textDocument/typeDefinition")
	if !ast.IsIdentifier(node) && !super && !constructor {
		return out, false
	}
	superMember := ast.IsPropertyAccessExpression(node.Parent) && node.Parent.Name() == node && ast.IsSuperProperty(node.Parent)
	if (extra || super || constructor || q.MergedDeclaration || q.CallableBinding) && (len(file.Diagnostics()) != 0 || len(file.JSDiagnostics()) != 0) {
		return out, false
	}
	if constructor {
		// On an overload declaration, both commands select the body or
		// the last signature of an ambient constructor.
		_, done := prog.GetTypeCheckerForFile(ctx, file)
		defer done()
		if symbol := node.Parent.Symbol(); symbol != nil {
			out.Sites, _ = checkedDeclarationSites(ctx, host, files, signatureDeclarations(symbol))
		}
		return out, len(out.Sites) > 0
	}
	if q.JavaScript && extra && invalidTypedRequire(file, node) {
		return out, false
	}
	if q.JavaScript && (super || superMember) && (extra || q.Method == "textDocument/definition") && invalidSuperRequire(file, node) {
		return out, false
	}
	if q.MergedDeclaration && q.Method == "textDocument/definition" {
		out.Sites = mergedSites(ctx, prog, file, node, host, files)
		return out, len(out.Sites) > 1
	}
	direct := q.Method == "textDocument/definition" || q.JavaScript && q.Method == "textDocument/references"
	call := direct && !super && ast.IsCallExpression(node.Parent) && node.Parent.AsCallExpression().Expression == node
	namespace := q.Method == "textDocument/references" && !q.JavaScript && namespaceFunction(node)
	if q.CallableBinding && !ast.IsCallOrNewExpressionTarget(node, true, true) {
		return out, false
	}
	if q.JavaScript && q.CallableBinding {
		out.Sites = jsConstructorSites(ctx, prog, file, node, host, files)
		return out, len(out.Sites) == 2
	}
	if q.JavaScript && (q.Method == "textDocument/definition" || q.Method == "textDocument/typeDefinition") &&
		ast.IsQualifiedName(node.Parent) && node.Parent.AsQualifiedName().Left == node && ast.IsTypeReferenceNode(node.Parent.Parent) {
		if sites, handled := jsdocNamespaceSite(ctx, prog, file, node, files); handled {
			out.Sites = sites
			return out, len(out.Sites) > 0
		}
	}
	accessor := q.Method == "textDocument/definition" && ast.IsAccessor(node.Parent) && node.Parent.Name() == node
	docRef := !q.JavaScript && q.Method == "textDocument/definition" && ast.IsJSDocNameReferenceContext(node)
	if !extra && !super && !call && !q.CallableBinding && !accessor && !isMember(node) && !namespace && !docRef {
		return out, false
	}
	if unresolvedReceiver(ctx, prog, file, node, q.Method == "textDocument/definition" && !q.JavaScript) {
		return out, false
	}
	if q.JavaScript && !super && strings.Contains(file.Text(), "@param") && strings.Contains(file.Text(), "require") &&
		(q.Method == "textDocument/typeDefinition" || ast.IsPropertyAccessExpression(node.Parent) && node.Parent.Name() == node) {
		c, done := prog.GetTypeCheckerForFile(ctx, file)
		target := (javascriptBindings{}).jsdocPropertyTarget(c, node)
		done()
		if target != nil {
			file = ast.GetSourceFileOfNode(target)
			if !files.Contains(file.FileName()) || !soundSyntax(file) || replacedJSMember(file, target) {
				return out, false
			}
			site := memberSite(host.Converters(), file, target)
			if ast.IsClassDeclaration(target.Parent) {
				out.Sites = []Site{site}
				return out, true
			}
			node, q.At = target, site.Range.Start
			uri = lsconv.FileNameToDocumentURI(site.Path)
			doc.Uri = uri
		}
	}
	if q.JavaScript && !extra && !super {
		return javascriptNavigation(ctx, prog, service, host, doc, file, node, files, q)
	}
	var locations []lsproto.Location
	var omit []Site
	switch q.Method {
	case "textDocument/definition", "textDocument/typeDefinition", "textDocument/implementation":
		q.Cache.remember(name, prog.SourceFiles())
		var reply lsproto.DefinitionResponse
		var err error
		switch q.Method {
		case "textDocument/typeDefinition":
			if sites, handled := callTypeSites(ctx, prog, file, node, host, files); handled {
				out.Sites = sites
				return out, len(sites) > 0
			}
			reply, err = service.ProvideTypeDefinition(ctx, uri, q.At)
		case "textDocument/implementation":
			// A super access invokes the base value directly. Searching
			// subclasses here would include the current override itself.
			if super || superMember {
				c, done := prog.GetTypeCheckerForFile(ctx, file)
				defer done()
				symbol := resolvedNavigationSymbol(c, node)
				if symbol == nil || symbol.ValueDeclaration == nil {
					return out, false
				}
				out.Sites, _ = checkedDeclarationSites(ctx, host, files, []*ast.Node{symbol.ValueDeclaration})
				return out, len(out.Sites) > 0
			}
			out.ReferenceTarget, out.MemberImplementation, out.KeepReceiver = implementationTarget(ctx, prog, file, node, host)
			reply, err = service.ProvideImplementations(ctx, &lsproto.ImplementationParams{TextDocument: doc, Position: q.At}, nil)
		default:
			if sites := unionSites(ctx, prog, file, node, host, files); len(sites) > 0 {
				out.Sites = sites
				return out, true
			}
			reply, err = service.ProvideDefinition(ctx, uri, q.At)
		}
		if err != nil {
			return out, false
		}
		if reply.Locations != nil {
			locations = *reply.Locations
		}
		if reply.Location != nil {
			locations = append(locations, *reply.Location)
		}
		// A class or callable variable is a separate definition from the
		// signature it invokes. Keep the service's checked pair together.
		if q.CallableBinding && len(locations) < 2 {
			return out, false
		}
		if !extra && !super && !q.CallableBinding && !docRef && (call || len(locations) > 1) {
			if selected, resolved := selectOverload(ctx, prog, file, host, node, locations); resolved {
				locations = []lsproto.Location{selected}
			} else if call {
				// An unresolved import can point to its own binding. Only
				// redirect a plain call when there is a checked signature.
				return out, false
			}
		}
	case "textDocument/references":
		var methods []Site
		out.ReferenceTarget, methods = referenceTarget(ctx, prog, file, node, host)
		if len(q.ReceiverCalls) > 0 {
			if !q.JavaScript && len(methods) > 0 && reason != "typescriptConfigPartial" {
				out.Sites = checkedReceiverCalls(ctx, prog, file, node, host, files, q.ReceiverCalls)
			}
			return out, len(out.Sites) > 0
		}
		q.Cache.remember(name, prog.SourceFiles())
		include := q.IncludeDeclaration
		if !include && q.ReserveImports == nil && ast.IsDeclarationName(node) && node.Parent.Parent != nil && ast.IsObjectLiteralExpression(node.Parent.Parent) {
			out.OmitDeclaration = memberSite(host.Converters(), file, node)
			include = true
		} else if !include && len(methods) != 0 {
			// Implementations and overrides refer to the selected method.
			// Ask the checker for these related symbols and remove every
			// declaration of the selected symbol, including overloads.
			omit, include = methods, true
		}
		reply, err := service.ProvideReferences(ctx, &lsproto.ReferenceParams{TextDocument: doc, Position: q.At, Context: &lsproto.ReferenceContext{IncludeDeclaration: include}}, nil)
		if err != nil || reply.Locations == nil {
			return out, false
		}
		locations = *reply.Locations
		if !q.JavaScript && len(methods) != 0 {
			locations = explicitObjectMethodReferences(ctx, prog, file, node, host, locations, false)
			if q.CollectReceivers != nil && q.CollectReceivers() {
				out.MissingReceivers = missingReceivers(ctx, prog, file, roots[1:], node.Text())
			}
		}
	case "textDocument/rename":
		if reason == "typescriptConfigPartial" {
			return out, false
		}
		info := service.GetRenameInfo(ctx, q.NewName, uri, q.At)
		if !info.CanRename || info.FileToRename != "" {
			return out, false
		}
		out.Name = strings.Clone(node.Text())
		out.Range = info.TriggerSpan
		if q.NewName == "" {
			if !objectPropertyName(ctx, prog, file, node) {
				return out, true
			}
			reply, err := service.ProvideReferences(ctx, &lsproto.ReferenceParams{TextDocument: doc, Position: q.At, Context: &lsproto.ReferenceContext{IncludeDeclaration: true}}, nil)
			if err != nil || reply.Locations == nil {
				return MemberResult{}, false
			}
			locations = *reply.Locations
		} else {
			locations = memberRename(ctx, service, host, doc, q.At, q.NewName)
		}
		// Never authorize a subset of a rename. The caller may skip
		// prepareRename, so validate the actual edits independently.
		if len(locations) == 0 || len(explicitObjectMethodReferences(ctx, prog, file, node, host, locations, true)) != len(locations) {
			return MemberResult{}, false
		}
		if q.NewName == "" {
			return out, true
		}
	}
	for _, loc := range locations {
		path := loc.Uri.FileName()
		if !files.Contains(path) {
			if q.Method == "textDocument/rename" {
				return MemberResult{}, false
			}
			continue
		}
		if extra || docRef {
			target := prog.GetSourceFile(path)
			if target == nil || len(target.Diagnostics()) != 0 || len(target.JSDiagnostics()) != 0 {
				continue
			}
			if (docRef || q.Method == "textDocument/implementation") && importOrExportAlias(host, target, loc.Range.Start) {
				continue
			}
		}
		site := Site{path, loc.Range}
		if !slices.Contains(omit, site) {
			out.Sites = append(out.Sites, site)
		}
	}
	return out, len(out.Sites) > 0
}

// Only follow a single declared member or overloads of that same member.
// In particular, a union can have unrelated properties with the same name.
func referenceTarget(ctx context.Context, prog *compiler.Program, file *ast.SourceFile, node *ast.Node, host memberHost) (Site, []Site) {
	c, done := prog.GetTypeCheckerForFile(ctx, file)
	defer done()
	s := c.GetSymbolAtLocation(node)
	if s == nil || len(s.Declarations) == 0 {
		return Site{}, nil
	}
	first := s.Declarations[0]
	if first == nil || first.Parent == nil {
		return Site{}, nil
	}
	methods := ast.IsClassLike(first.Parent) || ast.IsInterfaceDeclaration(first.Parent)
	for _, d := range s.Declarations {
		if d == nil || d.Parent != first.Parent {
			return Site{}, nil
		}
		methods = methods && (ast.IsMethodDeclaration(d) || d.Kind == ast.KindMethodSignature)
		id := d.Name()
		if !(isMember(id) || namespaceFunction(id)) || id.Text() != node.Text() {
			return Site{}, nil
		}
	}
	f, conv := ast.GetSourceFileOfNode(first), host.Converters()
	target := memberSite(conv, f, first.Name())
	if !methods {
		return target, nil
	}
	sites := []Site{target}
	for _, d := range s.Declarations[1:] {
		sites = append(sites, memberSite(conv, f, d.Name()))
	}
	return target, sites
}

// Namespace functions have a plain local declaration but callers use a
// property access on the exported namespace. Private functions stay local.
func namespaceFunction(id *ast.Node) bool {
	if id == nil || !ast.IsIdentifier(id) || id.Parent == nil {
		return false
	}
	d := id.Parent
	return ast.IsFunctionDeclaration(d) && d.Name() == id &&
		d.Parent != nil && ast.IsModuleBlock(d.Parent) && ast.GetCombinedModifierFlags(d)&ast.ModifierFlagsExport != 0
}

// NamespaceFunctionAt separates local functions from exported namespace
// functions before building a project for a reference query.
func NamespaceFunctionAt(path, text string, offset int) (ok bool) {
	if !strings.Contains(text, "namespace") && !strings.Contains(text, "module") {
		return false
	}
	defer func() {
		if recover() != nil {
			ok = false
		}
	}()
	return namespaceFunction(astnav.GetTouchingPropertyName(parseBuffer(path, text), offset))
}

// A missing constructor passed to make<T extends Base>() can cause the
// checker to recover T as Base. Do not turn that fallback into navigation
// or edits. An explicit annotation on the receiver still owns its type.
func unresolvedReceiver(ctx context.Context, prog *compiler.Program, file *ast.SourceFile, name *ast.Node, definition bool) bool {
	if !ast.IsPropertyAccessExpression(name.Parent) || name.Parent.Name() != name {
		return false
	}
	receiver := name.Parent.Expression()
	c, done := prog.GetTypeCheckerForFile(ctx, file)
	defer done()
	if ast.IsIdentifier(receiver) {
		sym := c.GetSymbolAtLocation(receiver)
		if sym == nil || sym.ValueDeclaration == nil || !ast.IsVariableDeclaration(sym.ValueDeclaration) {
			return false
		}
		decl := sym.ValueDeclaration
		if decl.Type() != nil || decl.Initializer() == nil {
			return false
		}
		receiver = decl.Initializer()
	}
	var missing ast.Visitor
	missing = func(n *ast.Node) bool {
		if ctx.Err() != nil {
			return true
		}
		if definition && ast.IsFunctionLikeDeclaration(n.Parent) && n.Parent.Body() == n && fixedReceiverResult(c, receiver) {
			return false
		}
		if !ast.IsIdentifier(n) {
			return n.ForEachChild(missing)
		}
		symbol := c.GetSymbolAtLocation(n)
		if symbol == nil {
			return !ast.IsIdentifierName(n)
		}
		return symbol.Flags&ast.SymbolFlagsAlias != 0 && c.IsUnknownSymbol(c.GetAliasedSymbol(symbol))
	}
	return missing(receiver)
}

// A call may return every overload plus its implementation. Only narrow that
// set if the checker resolves to one of the locations the service returned.
func selectOverload(ctx context.Context, prog *compiler.Program, file *ast.SourceFile, host memberHost, node *ast.Node, sites []lsproto.Location) (lsproto.Location, bool) {
	if ast.IsPropertyAccessExpression(node.Parent) && node.Parent.Name() == node {
		node = node.Parent
	}
	call := node.Parent
	if call == nil || !ast.IsCallExpression(call) || call.Expression() != node {
		return lsproto.Location{}, false
	}
	checker, done := prog.GetTypeCheckerForFile(ctx, file)
	defer done()
	sig := checker.GetResolvedSignature(call)
	if sig == nil || sig.Declaration() == nil || sig.Declaration().Name() == nil {
		return lsproto.Location{}, false
	}
	name := sig.Declaration().Name()
	target := ast.GetSourceFileOfNode(name)
	at, _ := host.Converters().ToLSPPosition(target, core.TextPos(scanner.SkipTrivia(target.Text(), name.Pos())))
	for _, loc := range sites {
		if loc.Uri.FileName() == target.FileName() && loc.Range.Start == at {
			return loc, true
		}
	}
	return lsproto.Location{}, false
}

func newLanguageService(prog *compiler.Program, name string) (*ls.LanguageService, memberHost) {
	host := memberHost{FS: prog.Host().FS(), lines: map[string]*lsconv.LSPLineMap{}}
	return ls.NewLanguageService("", prog, host, name), host
}

func contextualKey(file *ast.SourceFile, start int) bool {
	token := astnav.FindPrecedingToken(file, start)
	if token == nil || token.Parent == nil {
		return false
	}
	switch token.Parent.Kind {
	case ast.KindObjectLiteralExpression, ast.KindObjectBindingPattern, ast.KindNamedImports, ast.KindNamedExports:
		return true
	}
	return false
}

const memberLimit = 256

// Assignments can introduce properties. Avoid inferred return types and
// contextual arguments where changing the callee can feed back into the receiver.
func extendableMember(file *ast.SourceFile, q MemberQuery, list *lsproto.CompletionList) bool {
	if list.IsIncomplete || len(list.Items) == 0 || len(list.Items) > memberLimit {
		return false
	}
	if q.Contextual || q.Prefix == "" || len(file.Diagnostics()) != 0 {
		return false
	}
	name := astnav.GetTouchingPropertyName(file, q.Offset)
	if !isMember(name) || !ast.IsPropertyAccessExpression(name.Parent) ||
		name.End() != q.Offset || name.Text() != q.Prefix {
		return false
	}
	expr := name.Parent
	if ast.IsCallExpression(expr.Parent) && expr.Parent.Expression() == expr {
		expr = expr.Parent
		if ast.IsReturnStatement(expr.Parent) {
			fn := ast.GetContainingFunction(expr)
			return fn != nil && fn.Type() != nil
		}
	} else if q.JavaScript {
		// JS property writes and inferred declarations can introduce members.
		// Only extend a call, never a bare property.
		return false
	}
	return ast.IsExpressionStatement(expr.Parent)
}

// IsIdentifierExtension uses the compiler's identifier rules for inserted text.
func IsIdentifierExtension(text string) bool {
	for _, ch := range text {
		if !scanner.IsIdentifierPart(ch) {
			return false
		}
	}
	return text != ""
}

func memberCompletion(ctx context.Context, service *ls.LanguageService, uri lsproto.DocumentUri, file *ast.SourceFile, q MemberQuery) (MemberResult, bool) {
	var out MemberResult
	reply, err := service.ProvideCompletion(ctx, uri, q.At, nil)
	if err != nil || reply.List == nil {
		return out, false
	}
	if q.JavaScript {
		// Unchecked JS offers every word in the current file. Remove these
		// before deciding whether we have a complete list of real members.
		reply.List.Items = slices.DeleteFunc(reply.List.Items, func(item *lsproto.CompletionItem) bool {
			return item.SortText != nil && *item.SortText == string(ls.SortTextJavascriptIdentifiers)
		})
	}
	if extendableMember(file, q, reply.List) {
		out.MemberOrder = make([]Candidate, len(reply.List.Items))
	}
	// Prioritize the typed prefix before truncating wide interfaces. Keep
	// other candidates for clients doing their own fuzzy matching.
	for _, matching := range []bool{true, false} {
		for i, item := range reply.List.Items {
			if strings.HasPrefix(item.Label, q.Prefix) != matching {
				continue
			}
			c := Candidate{Label: strings.Clone(item.Label)}
			if item.Kind != nil {
				c.Kind = int(*item.Kind)
			}
			if out.MemberOrder != nil {
				out.MemberOrder[i] = c
			}
			out.Items = append(out.Items, c)
			if len(out.Items) >= memberLimit {
				return out, true
			}
		}
		if q.Prefix == "" {
			break
		}
	}
	return out, true
}

// The compiler may return alias rewrites or an edit which would capture an
// existing property. Accept only uniform, collision-free replacements. The
// server separately verifies each spelling, source version and edit range.
func memberRename(ctx context.Context, service *ls.LanguageService, host memberHost, doc lsproto.TextDocumentIdentifier, at Position, newName string) []lsproto.Location {
	var locations []lsproto.Location
	reply, err := service.ProvideRename(ctx, &lsproto.RenameParams{TextDocument: doc, Position: at, NewName: newName}, nil)
	if err != nil || reply.WorkspaceEdit == nil || reply.WorkspaceEdit.Changes == nil {
		return nil
	}
	for target, edits := range *reply.WorkspaceEdit.Changes {
		for _, edit := range edits {
			if edit.NewText != newName || collides(ctx, service.GetProgram(), host, target, edit.Range.Start, newName) {
				return nil
			}
			locations = append(locations, lsproto.Location{Uri: target, Range: edit.Range})
		}
	}
	return locations
}

func isMember(n *ast.Node) bool {
	if n == nil || n.Parent == nil || !ast.IsIdentifier(n) {
		return false
	}
	switch n.Parent.Kind {
	case ast.KindPropertyAccessExpression, ast.KindPropertySignature, ast.KindPropertyDeclaration, ast.KindMethodDeclaration, ast.KindMethodSignature, ast.KindPropertyAssignment:
		return n.Parent.Name() == n
	}
	return false
}

func collides(ctx context.Context, prog *compiler.Program, host memberHost, uri lsproto.DocumentUri, at Position, name string) bool {
	file := prog.GetSourceFile(uri.FileName())
	if file == nil {
		return true
	}
	positions := lsconv.FromLSPPositionForSourceFile(host.Converters(), file, at, spanmap.FeatureRename)
	if len(positions) != 1 {
		return true
	}
	atByte := positions[0].Position
	node := astnav.GetTouchingPropertyName(file, int(atByte))
	if !isMember(node) {
		return true
	}
	if node.Text() == name {
		return false
	}
	checker, done := prog.GetTypeChecker(ctx)
	defer done()
	receiver := node.Parent.Parent
	if ast.IsPropertyAccessExpression(node.Parent) {
		receiver = node.Parent.Expression()
	}
	return checker.GetPropertyOfType(checker.GetTypeAtLocation(receiver), name) != nil
}
