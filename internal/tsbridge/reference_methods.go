package tsbridge

import (
	"context"
	"slices"

	"github.com/microsoft/typescript-go/internal/ast"
	"github.com/microsoft/typescript-go/internal/astnav"
	"github.com/microsoft/typescript-go/internal/compiler"
	"github.com/microsoft/typescript-go/internal/ls/lsconv"
	"github.com/microsoft/typescript-go/internal/lsp/lsproto"
	"github.com/microsoft/typescript-go/internal/spanmap"
)

// A normal prepareRename does not enumerate edits. An Object property
// can bring unrelated members into the rename, including in projects that
// supply their own global declarations. Check those candidates up front.
func objectPropertyName(ctx context.Context, prog *compiler.Program, file *ast.SourceFile, id *ast.Node) bool {
	c, done := prog.GetTypeCheckerForFile(ctx, file)
	defer done()
	object := c.GetGlobalSymbol("Object", ast.SymbolFlagsType, nil)
	return object != nil && object.Members[id.Text()] != nil
}

// A property lookup on an implemented interface can fall through to Object.
// Two classes implementing markers that do not declare that property do
// not thereby share an override. Only follow explicit member declarations.
func explicitObjectMethodReferences(ctx context.Context, prog *compiler.Program, file *ast.SourceFile, id *ast.Node, host memberHost, sites []lsproto.Location, editing bool) []lsproto.Location {
	c, done := prog.GetTypeCheckerForFile(ctx, file)
	defer done()
	object := c.GetGlobalSymbol("Object", ast.SymbolFlagsType, nil)
	if object == nil || object.Members[id.Text()] == nil {
		return sites
	}
	selected := resolvedNavigationSymbol(c, id)
	if selected == nil || selected.Parent == nil || selected.Parent == object {
		if editing {
			return nil
		}
		return sites
	}
	if selected.IsStatic() {
		return sites
	}
	name := selected.Name
	methods := func(owner *ast.Symbol) map[*ast.Symbol]bool {
		found := map[*ast.Symbol]bool{}
		seen := map[*ast.Symbol]bool{}
		work := []*ast.Symbol{owner}
		for len(work) > 0 && ctx.Err() == nil {
			s := work[len(work)-1]
			work = work[:len(work)-1]
			if s == nil || s == object || seen[s] {
				continue
			}
			seen[s] = true
			if declared := s.Members[name]; declared != nil {
				found[declared] = true
			}
			for _, d := range s.Declarations {
				if !ast.IsClassLike(d) && !ast.IsInterfaceDeclaration(d) {
					continue
				}
				for _, kind := range []ast.Kind{ast.KindExtendsKeyword, ast.KindImplementsKeyword} {
					for _, base := range ast.GetHeritageElements(d, kind) {
						if t := c.GetTypeAtLocation(base); t != nil {
							work = append(work, t.Symbol())
						}
					}
				}
			}
		}
		return found
	}
	family := methods(selected.Parent)
	if len(family) == 0 {
		if editing {
			return nil
		}
		return sites
	}
	checked := map[*ast.Symbol]bool{}
	shared := func(s *ast.Symbol) bool {
		// Leave structural literals, aliases and contextual declarations
		// to the language service. Require a named owner to edit.
		if s.Parent == nil || s.Parent.Flags&(ast.SymbolFlagsClass|ast.SymbolFlagsInterface) == 0 || s.IsStatic() {
			return !editing
		}
		if ok, seen := checked[s.Parent]; seen {
			return ok
		}
		checked[s.Parent] = false
		for member := range methods(s.Parent) {
			if family[member] {
				checked[s.Parent] = true
				break
			}
		}
		return checked[s.Parent]
	}
	conv := host.Converters()
	return slices.DeleteFunc(sites, func(loc lsproto.Location) bool {
		if ctx.Err() != nil {
			return true
		}
		source := prog.GetSourceFile(loc.Uri.FileName())
		if source == nil {
			return editing
		}
		pos := lsconv.FromLSPPositionForSourceFile(conv, source, loc.Range.Start, spanmap.FeatureReferences)
		if len(pos) != 1 || !pos[0].Fidelity.IsExact() {
			return editing
		}
		node := astnav.GetTouchingPropertyName(source, int(pos[0].Position))
		if node == nil || !ast.IsIdentifier(node) || node.Text() != name {
			return editing
		}
		sym := resolvedNavigationSymbol(c, node)
		if sym == nil {
			return editing
		}
		roots := c.GetRootSymbols(sym)
		if editing {
			// Reading a union can refer to any one of its members. A
			// replacement must be valid for every constituent.
			return len(roots) == 0 || slices.ContainsFunc(roots, func(s *ast.Symbol) bool { return !shared(s) })
		}
		return !slices.ContainsFunc(roots, shared)
	})
}
