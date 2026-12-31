package tsbridge

import (
	"context"
	"strings"

	"github.com/microsoft/typescript-go/internal/ast"
	"github.com/microsoft/typescript-go/internal/astnav"
	"github.com/microsoft/typescript-go/internal/checker"
	"github.com/microsoft/typescript-go/internal/compiler"
	"github.com/microsoft/typescript-go/internal/ls"
	"github.com/microsoft/typescript-go/internal/ls/lsconv"
	"github.com/microsoft/typescript-go/internal/lsp/lsproto"
	"github.com/microsoft/typescript-go/internal/spanmap"
)

type ScriptInfo struct {
	MemberResult
	Hover     string
	Signature *lsproto.SignatureHelp
}

// Inspect uses the diagnostic host for TypeScript and JavaScript quick info,
// signatures and aliases. A local alias never requires edits in its exporter.
func Inspect(ctx context.Context, name, config string, files *FileSet, read func(string) (string, bool), q MemberQuery) (out ScriptInfo, ok bool) {
	defer func() {
		if recover() != nil {
			out, ok = ScriptInfo{}, false
		}
	}()
	if ctx.Err() != nil {
		return out, false
	}
	quick := q.Method != "textDocument/rename"
	options, reason := programOptions([]string{name}, config, q.JavaScript, files, read, quick)
	if q.Cache != nil {
		options.Host = reuseHost{options.Host, q.Cache.dependencies}
	}
	// An unrelated dependency can exhaust the input limit before the
	// checker reaches the direct require at the cursor. Prioritize nearby
	// imports for read-only JS queries just as we do for completion.
	const directLimit = 192 // leave room for project settings and ambient declarations
	if quick && q.JavaScript && len(files.files) > directLimit {
		options.Host = javascriptNearbyHost(ctx, name, options, directLimit)
	}
	prog := compiler.NewProgram(options)
	file := prog.GetSourceFile(name)
	if file == nil || ctx.Err() != nil {
		return out, false
	}
	q.Cache.remember(name, prog.SourceFiles())
	service, host := newLanguageService(prog, name)
	uri := lsconv.FileNameToDocumentURI(name)
	doc := lsproto.TextDocumentIdentifier{Uri: uri}
	if q.Method == "textDocument/signatureHelp" {
		reply, err := service.ProvideSignatureHelp(ctx, uri, q.At, nil)
		out.Signature = reply.SignatureHelp
		return out, err == nil && out.Signature != nil
	}
	node := astnav.GetTouchingPropertyName(file, q.Offset)
	if node == nil || !ast.IsIdentifier(node) {
		return out, false
	}
	symbol := service.GetSymbolAtLocation(ctx, node)
	alias := explicitImportAlias(file, symbol)
	switch q.Method {
	case "textDocument/hover":
		reply, err := service.ProvideHover(ctx, &lsproto.HoverParams{TextDocument: doc, Position: q.At})
		if err != nil || reply.Hover == nil || reply.Hover.Contents.MarkupContent == nil {
			return out, false
		}
		out.Hover = strings.Clone(reply.Hover.Contents.MarkupContent.Value)
		if reply.Hover.Range != nil {
			out.Range = *reply.Hover.Range
		}
		if q.JavaScript && alias {
			// The default CommonJS hover prints the exported property's name.
			// Display the in-scope binding and its inferred callable type.
			checker, done := prog.GetTypeCheckerForFile(ctx, file)
			defer done()
			out.Hover = "(alias) " + node.Text() + ": " + checker.TypeToString(checker.GetTypeAtLocation(node))
		}
		return out, out.Hover != ""
	case "textDocument/rename":
		if !alias || reason == "typescriptConfigPartial" || len(file.Diagnostics()) != 0 || len(file.JSDiagnostics()) != 0 {
			return out, false
		}
		info := service.GetRenameInfo(ctx, q.NewName, uri, q.At)
		if !info.CanRename || info.FileToRename != "" {
			return out, false
		}
		out.Name, out.Range = strings.Clone(node.Text()), info.TriggerSpan
		if q.NewName == "" || q.NewName == out.Name {
			return out, true
		}
		out.Sites = aliasEdits(ctx, service, host, file, symbol, &lsproto.RenameParams{TextDocument: doc, Position: q.At, NewName: q.NewName})
		return out, len(out.Sites) > 0
	}
	return out, false
}

func explicitImportAlias(file *ast.SourceFile, symbol *ast.Symbol) bool {
	if symbol == nil || len(symbol.Declarations) != 1 {
		return false
	}
	d := symbol.Declarations[0]
	if ast.GetSourceFileOfNode(d) != file {
		return false
	}
	switch d.Kind {
	case ast.KindImportSpecifier:
		return d.AsImportSpecifier().PropertyName != nil
	case ast.KindBindingElement:
		return d.AsBindingElement().PropertyName != nil && ast.IsObjectBindingPattern(d.Parent) &&
			ast.IsVariableDeclarationInitializedToRequire(d) && ast.GetCombinedModifierFlags(d.Parent.Parent)&ast.ModifierFlagsExport == 0
	}
	return false
}

// A TypeScript import can introduce both a type and a value. A local type
// parameter, for example, must not capture a renamed type reference.
const aliasMeanings = ast.SymbolFlagsValue | ast.SymbolFlagsType | ast.SymbolFlagsNamespace | ast.SymbolFlagsAlias

// Accept only exact replacements for this symbol in this file. Shorthand
// properties, public re-exports and captured names require a different edit.
func aliasEdits(ctx context.Context, service *ls.LanguageService, host memberHost, file *ast.SourceFile, symbol *ast.Symbol, params *lsproto.RenameParams) []Site {
	reply, err := service.ProvideRename(ctx, params, nil)
	if err != nil || reply.WorkspaceEdit == nil || reply.WorkspaceEdit.Changes == nil || len(*reply.WorkspaceEdit.Changes) != 1 {
		return nil
	}
	edits := (*reply.WorkspaceEdit.Changes)[params.TextDocument.Uri]
	checker, done := service.GetProgram().GetTypeCheckerForFile(ctx, file)
	defer done()
	conv := host.Converters()
	var sites []Site
	declared := false
	for _, edit := range edits {
		if edit.NewText != params.NewName || ctx.Err() != nil {
			return nil
		}
		positions := lsconv.FromLSPPositionForSourceFile(conv, file, edit.Range.Start, spanmap.FeatureRename)
		if len(positions) != 1 || !positions[0].Fidelity.IsExact() {
			return nil
		}
		node := astnav.GetTouchingPropertyName(file, int(positions[0].Position))
		if node == nil || !ast.IsIdentifier(node) || checker.GetSymbolAtLocation(node) != symbol {
			return nil
		}
		if checker.ResolveName(params.NewName, node, aliasMeanings, false) != nil {
			return nil
		}
		declared = declared || node == symbol.Declarations[0].Name()
		sites = append(sites, Site{Path: file.FileName(), Range: edit.Range})
	}
	if !declared || capturesUse(ctx, checker, file, symbol, params.NewName) {
		return nil
	}
	return sites
}

// A previously unbound reference to the new name would silently acquire the
// alias even when every proposed edit is individually collision-free.
func capturesUse(ctx context.Context, c *checker.Checker, file *ast.SourceFile, symbol *ast.Symbol, name string) bool {
	var visit ast.Visitor
	visit = func(n *ast.Node) bool {
		if ctx.Err() != nil {
			return true
		}
		if !ast.IsIdentifier(n) {
			return n.ForEachChild(visit)
		}
		return n.Text() == name && !ast.IsIdentifierName(n) &&
			c.ResolveName(name, n, aliasMeanings, false) == nil &&
			c.ResolveName(symbol.Name, n, aliasMeanings, false) == symbol
	}
	return file.ForEachChild(visit)
}
