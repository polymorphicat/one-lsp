package tsbridge

import (
	"context"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/microsoft/typescript-go/internal/ast"
	"github.com/microsoft/typescript-go/internal/astnav"
	"github.com/microsoft/typescript-go/internal/checker"
	"github.com/microsoft/typescript-go/internal/compiler"
	"github.com/microsoft/typescript-go/internal/scanner"
)

// Offsets identify calls in a request's immutable sources. Never share
// compiler symbols or syntax nodes across programs.
type ReceiverCall struct {
	Path   string
	Offset int
}

type ReceiverImport struct{ File, Spec string }
type MissingReceiver struct {
	Call    ReceiverCall
	Imports []ReceiverImport
}

// Ignore identifiers in deferred callback bodies only for a call with
// one explicitly specified, non-generic return type. Otherwise, a missing
// import in that body could change inference or overload selection.
func fixedReceiverResult(c *checker.Checker, call *ast.Node) bool {
	kind := checker.SignatureKindCall
	if ast.IsNewExpression(call) {
		kind = checker.SignatureKindConstruct
	} else if !ast.IsCallExpression(call) {
		return false
	}
	signatures := c.GetSignaturesOfType(c.GetTypeAtLocation(call.Expression()), kind)
	if len(signatures) != 1 || len(signatures[0].TypeParameters()) != 0 {
		return false
	}
	d := signatures[0].Declaration()
	if !ast.IsFunctionLike(d) || len(d.TypeParameters()) > 0 {
		return false
	}
	return ast.IsConstructorDeclaration(d) || d.Type() != nil
}

func receiverCall(f *ast.SourceFile, pos int, name string) *ast.Node {
	n := astnav.GetTouchingPropertyName(f, pos)
	if n == nil || !ast.IsIdentifier(n) || n.Text() != name || n.End() != pos+len(name) {
		return nil
	}
	p := n.Parent
	if p == nil || !ast.IsPropertyAccessExpression(p) || p.Name() != n || p.Parent == nil || !ast.IsCallExpression(p.Parent) || p.Parent.Expression() != p {
		return nil
	}
	return n
}

// Collect the modules referenced by the receiver's actual bindings, including
// explicit factory returns and imported class or service arguments. Limit
// traversal even for cyclic declarations. Hints alone never produce a site.
func receiverDependencies(ctx context.Context, c *checker.Checker, receiver *ast.Node) []ReceiverImport {
	var imports []ReceiverImport
	seen := map[*ast.Node]bool{}
	var visit func(*ast.Node)
	visit = func(n *ast.Node) {
		if n == nil || seen[n] || len(seen) >= 32 || ctx.Err() != nil {
			return
		}
		seen[n] = true
		switch n.Kind {
		case ast.KindCallExpression:
			call := n.AsCallExpression()
			visit(n.Expression())
			if len(call.Arguments.Nodes) > 0 {
				visit(call.Arguments.Nodes[0])
			}
			return
		case ast.KindNonNullExpression, ast.KindParenthesizedExpression, ast.KindNewExpression, ast.KindAwaitExpression, ast.KindElementAccessExpression:
			visit(n.Expression())
			return
		case ast.KindTypeReference:
			visit(n.AsTypeReferenceNode().TypeName)
			return
		case ast.KindArrayType:
			visit(n.AsArrayTypeNode().ElementType)
			return
		case ast.KindPropertyAccessExpression:
			visit(n.Expression())
			n = n.Name()
		case ast.KindIdentifier:
		default:
			return
		}
		sym := c.GetSymbolAtLocation(n)
		if sym == nil || len(sym.Declarations) != 1 {
			return
		}
		d := sym.Declarations[0]
		if sym.Flags&ast.SymbolFlagsAlias != 0 {
			for p := d; p != nil && !ast.IsSourceFile(p); p = p.Parent {
				if ast.IsImportDeclaration(p) {
					spec := p.AsImportDeclaration().ModuleSpecifier
					if ast.IsStringLiteral(spec) && (strings.HasPrefix(spec.Text(), "./") || strings.HasPrefix(spec.Text(), "../")) {
						dep := ReceiverImport{ast.GetSourceFileOfNode(p).FileName(), spec.Text()}
						if !slices.Contains(imports, dep) {
							imports = append(imports, dep)
						}
					}
					return
				}
			}
			return
		}
		switch d.Kind {
		case ast.KindVariableDeclaration, ast.KindParameter, ast.KindPropertyDeclaration, ast.KindPropertySignature:
			if t := d.Type(); t != nil {
				visit(t)
			} else {
				visit(d.Initializer())
			}
		case ast.KindFunctionDeclaration, ast.KindMethodDeclaration, ast.KindMethodSignature, ast.KindGetAccessor:
			visit(d.Type())
		}
	}
	visit(receiver)
	return imports
}

func missingReceivers(ctx context.Context, prog *compiler.Program, f *ast.SourceFile, roots []string, name string) (unresolved []MissingReceiver) {
	// Optional inspection must not discard a valid language-service response.
	defer func() {
		if recover() != nil {
			unresolved = nil
		}
	}()
	c, done := prog.GetTypeCheckerForFile(ctx, f)
	defer done()
	pattern := "." + name
	for _, root := range roots {
		src := prog.GetSourceFile(root)
		if src == nil || ast.IsInJSFile(src.AsNode()) || len(src.Diagnostics()) != 0 {
			continue
		}
		text := src.Text()
		for start := 0; start < len(text); {
			if ctx.Err() != nil || len(unresolved) >= 256 {
				return unresolved
			}
			i := strings.Index(text[start:], pattern)
			if i < 0 {
				break
			}
			pos := start + i + 1
			start = pos + len(name)
			// Avoid a syntax-tree lookup for ".getValue" when checking
			// ".get". Keep trivia, generics, optional calls and escapes
			// on the ordinary path. A spelling never establishes a binding.
			if next, _ := utf8.DecodeRuneInString(text[start:]); scanner.IsIdentifierPart(next) {
				continue
			}
			id := receiverCall(src, pos, name)
			if id == nil {
				continue
			}
			if s := c.GetSymbolAtLocation(id); s != nil && !c.IsUnknownSymbol(s) && len(s.Declarations) > 0 {
				continue
			}
			imports := receiverDependencies(ctx, c, id.Parent.Expression())
			if len(imports) > 0 {
				unresolved = append(unresolved, MissingReceiver{Call: ReceiverCall{root, pos}, Imports: imports})
			}
		}
	}
	return unresolved
}

// Recheck only the missing calls. Both symbols must resolve within the same
// program, with one unambiguous root and a concrete receiver.
func checkedReceiverCalls(ctx context.Context, prog *compiler.Program, f *ast.SourceFile, id *ast.Node, host memberHost, files *FileSet, calls []ReceiverCall) []Site {
	c, done := prog.GetTypeCheckerForFile(ctx, f)
	defer done()
	selected := resolvedNavigationSymbol(c, id)
	if selected == nil {
		return nil
	}
	target := c.GetRootSymbols(selected)
	if len(target) != 1 {
		return nil
	}
	var out []Site
	for _, call := range calls {
		if ctx.Err() != nil {
			return nil
		}
		if !files.Contains(call.Path) {
			continue
		}
		source := prog.GetSourceFile(call.Path)
		if source == nil || len(source.Diagnostics()) != 0 {
			continue
		}
		n := receiverCall(source, call.Offset, id.Text())
		if n == nil {
			continue
		}
		s := resolvedNavigationSymbol(c, n)
		if s == nil {
			continue
		}
		roots := c.GetRootSymbols(s)
		if len(roots) != 1 || roots[0] != target[0] {
			continue
		}
		t := c.GetTypeAtLocation(n.Parent.Expression())
		if t == nil || t.Flags()&checker.TypeFlagsAnyOrUnknown != 0 {
			continue
		}
		out = append(out, memberSite(host.Converters(), source, n))
	}
	return out
}
