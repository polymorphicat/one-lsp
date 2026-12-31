package lexical

import (
	"context"
	"fmt"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	ts "github.com/tree-sitter/go-tree-sitter"
)

// Overload and extension method resolution are outside this check.
func (b *builder) csArguments(n *ts.Node) {
	fn, args := n.ChildByFieldName("function"), n.ChildByFieldName("arguments")
	if fn == nil || args == nil || n.HasError() || args.NamedChildCount() > maxCallArgs {
		return
	}
	if fn.Kind() == "member_access_expression" {
		fn = fn.ChildByFieldName("name")
	}
	if fn == nil || fn.Kind() != "identifier" {
		return
	}
	b.cs.literals = b.literalArguments(fn, args, b.cs.literals)
}

func (idx *Index) CSharpTypeProblems(ctx context.Context, uri string) []protocol.Diagnostic {
	f := idx.files[protocol.FilePath(uri)]
	if f == nil || f.cs == nil || f.partial {
		return nil
	}
	var out []protocol.Diagnostic
	for call := range f.cs.literals.calls {
		if len(out) >= 100 || ctx != nil && ctx.Err() != nil {
			break
		}
		defs := idx.Definition(uri, call[0].method.Start)
		if len(defs) != 1 {
			continue
		}
		target := idx.files[protocol.FilePath(defs[0].URI)]
		m := target.csMethodAt(defs[0].Range)
		if m == nil || m.unsupported || m.extension {
			continue
		}
		if target.exports[m.owner+"."+m.name].module == ambiguous {
			continue
		}
		slots, ok := m.bind(call)
		if !ok {
			continue
		}
		for i, arg := range call {
			if arg.kind == "" {
				continue
			}
			expected := m.parameters[slots[i]]
			if !csLiteralMismatch(expected, arg.kind) {
				continue
			}
			out = append(out, protocol.Diagnostic{Range: arg.span, Severity: 1, Code: "CS1503", Source: "one-lsp-csharp",
				Message: fmt.Sprintf("Argument %d: cannot convert %s literal to '%s'", arg.index+1, arg.kind, expected)})
			if len(out) == 100 {
				return out
			}
		}
	}
	return out
}

func csLiteralMismatch(expected, kind string) bool {
	switch expected {
	case "byte", "sbyte", "short", "ushort", "int", "uint", "long", "ulong", "float", "double", "decimal":
		return kind != "integer"
	case "string", "bool":
		return kind != expected
	}
	return false
}
