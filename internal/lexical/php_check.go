package lexical

import (
	"context"
	"fmt"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	ts "github.com/tree-sitter/go-tree-sitter"
)

func (b *builder) phpArguments(n, name *ts.Node) {
	if b.php == nil || !b.php.strict || name == nil || name.Kind() != "name" || n.HasError() {
		return
	}
	args := n.ChildByFieldName("arguments")
	if args == nil || args.NamedChildCount() > maxCallArgs {
		return
	}
	b.php.literals = b.literalArguments(name, args, b.php.literals)
}

// Scalar coercion is selected at the call site, not by the declaring file.
func (idx *Index) PHPTypeProblems(ctx context.Context, uri string) []protocol.Diagnostic {
	f := idx.files[protocol.FilePath(uri)]
	if f == nil || f.php == nil || f.partial || len(f.php.literals) == 0 {
		return nil
	}
	targets := make(map[protocol.Range]phpSignature)
	for _, arg := range f.php.literals {
		targets[arg.method] = phpSignature{}
	}
	for _, r := range f.refs {
		if _, ok := targets[r.span]; !ok {
			continue
		}
		if ctx != nil && ctx.Err() != nil {
			return nil
		}
		loc := idx.resolve(f, r)
		dep := idx.files[protocol.FilePath(loc.URI)]
		if dep != nil && dep.php != nil && !dep.partial {
			targets[r.span] = dep.php.signatures[loc.Range]
		}
	}
	var items []protocol.Diagnostic
	for call := range f.php.literals.calls {
		if ctx != nil && ctx.Err() != nil {
			return nil
		}
		sig := targets[call[0].method]
		slots, ok := sig.bind(call)
		if !ok {
			continue
		}
		for i, arg := range call {
			slot := slots[i]
			expected := sig.parameters[slot]
			got := arg.kind
			if got == "integer" {
				got = "int"
			}
			if got == "" || !phpScalarMismatch(expected, got) {
				continue
			}
			items = append(items, protocol.Diagnostic{Range: arg.span, Severity: 1, Source: "one-lsp-php", Code: "php.argument", Message: fmt.Sprintf("Argument %d expects %s, got %s", slot+1, expected, got)})
			if len(items) == 100 {
				return items
			}
		}
	}
	return items
}

// Only reject a literal if every alternative is a known scalar that
// rejects it. In strict mode integers still widen to floats.
func phpScalarMismatch(expected, got string) bool {
	if strings.HasPrefix(expected, "?") {
		if got == "null" {
			return false
		}
		expected = expected[1:]
	}
	for part := range strings.SplitSeq(expected, "|") {
		typ := strings.TrimSpace(part)
		switch typ {
		case "int", "float", "string", "bool", "null":
			if typ == got || typ == "float" && got == "int" {
				return false
			}
		default:
			return false
		}
	}
	return true
}
