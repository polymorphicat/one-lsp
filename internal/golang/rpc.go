package golang

import (
	"go/ast"
	"go/parser"
	"go/token"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	"github.com/polymorphicat/one-lsp/internal/rpc"
)

// Preserve source spelling, including import aliases. Only match a qualified
// selector when its complete receiver chain consists of identifiers.
func selector(x ast.Expr) string {
	switch n := x.(type) {
	case *ast.Ident:
		return n.Name
	case *ast.SelectorExpr:
		if prefix := selector(n.X); prefix != "" {
			return prefix + "." + n.Sel.Name
		}
	case *ast.ParenExpr:
		return selector(n.X)
	case *ast.IndexExpr:
		return selector(n.X)
	case *ast.IndexListExpr:
		return selector(n.X)
	}
	return ""
}
func rpcSite(call *ast.CallExpr, tf *token.File, cols corrections) (rpc.Site, bool) {
	id := baseName(call.Fun)
	if id == nil {
		return rpc.Site{}, false
	}
	return rpc.Site{Range: cols.span(tf, id), Name: id.Name, Qualified: selector(call.Fun)}, true
}

// Query the compact outline first. Only reparse a file containing a requested
// symbol, using the open editor buffer when present. No go/types load needed.
func (idx *Index) RPCDeclarations(names map[string]bool, visit func(rpc.Declaration)) {
	short := map[string]bool{}
	for name := range names {
		short[name[strings.LastIndexByte(name, '.')+1:]] = true
	}
	for _, s := range idx.files {
		var selected map[protocol.Position]protocol.CallItem
		for _, fn := range s.outline {
			if (fn.Kind != 6 && fn.Kind != 12) || !short[fn.Name] {
				continue
			}
			if _, ok := names[rpc.Qualified(fn)]; !ok {
				continue
			}
			if selected == nil {
				selected = map[protocol.Position]protocol.CallItem{}
			}
			selected[fn.Selection.Start] = fn
		}
		if len(selected) == 0 {
			continue
		}
		src := s.read()
		fs := token.NewFileSet()
		tree, _ := parser.ParseFile(fs, s.path, src, parseMode)
		if tree == nil {
			continue
		}
		tf := fs.File(tree.Pos())
		if tf == nil {
			continue
		}
		cols := columns(src)
		for _, decl := range tree.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			item, ok := selected[cols.position(tf, fn.Name.Pos())]
			if !ok || item.Name != fn.Name.Name {
				continue
			}
			d := rpc.Declaration{Item: item, Arity: fn.Type.Params.NumFields()}
			if names[rpc.Qualified(item)] {
				ast.Inspect(fn.Body, func(n ast.Node) bool {
					if call, ok := n.(*ast.CallExpr); ok {
						if site, ok := rpcSite(call, tf, cols); ok {
							d.Calls = append(d.Calls, site)
						}
					}
					return true
				})
			}
			visit(d)
		}
	}
}
