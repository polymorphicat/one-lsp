package lexical

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	ts "github.com/tree-sitter/go-tree-sitter"
)

// Scalar checks are conservative. Zig allows coercions, optional values,
// generic anytype arguments and user-defined types that need comptime.
func zigLiteralMismatch(want, got string) bool {
	if got == "" {
		return false
	}
	if base, ok := strings.CutPrefix(want, "?"); ok {
		if got == "null" {
			return false
		}
		want = base
	}
	switch want {
	case "bool":
		return got != "bool"
	case "[]const u8":
		return got != "string"
	case "f16", "f32", "f64", "f80", "f128", "comptime_float":
		return got != "integer" && got != "float"
	case "isize", "usize", "comptime_int":
		return got != "integer"
	}
	if len(want) > 1 && (want[0] == 'u' || want[0] == 'i') {
		if _, err := strconv.ParseUint(want[1:], 10, 16); err == nil {
			return got != "integer"
		}
	}
	return false
}

func zigLiteral(n *ts.Node) string {
	if n == nil {
		return ""
	}
	if n.Kind() == "unary_expression" && zigChild(n, "-") != nil {
		n = n.ChildByFieldName("argument")
		if n == nil {
			return ""
		}
	}
	return argumentKind(n)
}

func zigProblem(span protocol.Range, want, got, code string) protocol.Diagnostic {
	return protocol.Diagnostic{Range: span, Code: code, Message: fmt.Sprintf("Expected %s, got %s", want, got), Severity: 1, Source: "one-lsp"}
}

func (z *zigScanner) checkLiteral(typ string, value *ts.Node, code string) {
	if z.partial || len(z.problems) >= 50 {
		return
	}
	if got := zigLiteral(value); zigLiteralMismatch(typ, got) {
		z.problems = append(z.problems, zigProblem(z.span(value), typ, got, code))
	}
}

func (z *zigScanner) callLiterals(call, fn *ts.Node) {
	if z.partial || call.NamedChildCount() > maxCallArgs+1 {
		return
	}
	id := fn
	if fn.Kind() == "field_expression" {
		id = fn.ChildByFieldName("member")
	}
	if id == nil || id.Kind() != "identifier" {
		return
	}
	method := z.span(id)
	start := len(z.zig.literals)
	arity := 0
	for i := uint(0); i < call.ChildCount(); i++ {
		arg := call.Child(i)
		if arg.Id() == fn.Id() || arg.IsExtra() || arg.Kind() == "(" || arg.Kind() == ")" || arg.Kind() == "," {
			continue
		}
		if got := zigLiteral(arg); got != "" {
			z.zig.literals = append(z.zig.literals, literalArgument{method: method, index: arity, kind: got, span: z.span(arg)})
		}
		arity++
	}
	for i := start; i < len(z.zig.literals); i++ {
		z.zig.literals[i].arity = arity
	}
}

// Load only the chains for calls with a checkable literal, using the same
// root-checked manifest and alias walk as definition.
func (idx *Index) ZigInputs(path string, load func(string)) {
	f := idx.files[path]
	if f == nil || f.zig == nil || f.partial || len(f.zig.literals) == 0 {
		return
	}
	imported := idx.loadModule(load)
	for _, hit := range f.zigCalls() {
		if hit.target.module == zigMember {
			idx.resolveWith(f, hit, imported)
		}
	}
}

func (f *file) zigCalls() map[protocol.Range]ref {
	targets := make(map[protocol.Range]ref)
	for _, literal := range f.zig.literals {
		targets[literal.method] = ref{}
	}
	for _, r := range f.refs {
		if _, ok := targets[r.span]; ok {
			targets[r.span] = r
		}
	}
	return targets
}

func (idx *Index) ZigProblems(ctx context.Context, uri string) []protocol.Diagnostic {
	f := idx.files[protocol.FilePath(uri)]
	if f == nil || f.zig == nil || f.partial || len(f.zig.literals) == 0 {
		return idx.Problems(uri)
	}
	targets := f.zigCalls()
	locals := make(map[protocol.Range]*zigDecl)
	for _, decl := range f.zig.decls {
		if decl.kind == 12 {
			locals[decl.span] = decl
		}
	}
	items := append([]protocol.Diagnostic(nil), f.problems...)
	for call := range f.zig.literals.calls {
		if ctx != nil && ctx.Err() != nil {
			return nil
		}
		target := targets[call[0].method].target
		decl := locals[target.span]
		skip := 0
		if target.module == zigMember {
			v := zigResolve(f, target.name, idx.imported)
			if v.file == nil || v.file.partial {
				continue
			}
			decl = v.decl
			if v.bound {
				skip = 1
			}
		}
		if decl == nil || decl.sig == nil || len(decl.sig.params) != call[0].arity+skip {
			continue
		}
		for _, arg := range call {
			if len(items) >= 100 {
				return items
			}
			slot := arg.index + skip
			if slot >= 0 && slot < len(decl.sig.params) && zigLiteralMismatch(decl.sig.params[slot], arg.kind) {
				items = append(items, zigProblem(arg.span, decl.sig.params[slot], arg.kind, "zig.argument"))
			}
		}
	}
	return items
}
