package lexical

import (
	"fmt"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	ts "github.com/tree-sitter/go-tree-sitter"
)

// Check only direct calls to unambiguous, unconditional functions in this
// source file. A primitive parameter has no user-defined implicit conversion.
// Do not infer signatures from a macro expansion, a method or a generic bound.
type rustCall struct {
	id, args *ts.Node
	scope    *scope
}

func (b *builder) checkRustCalls(root *ts.Node) {
	if b.partial || len(b.calls) == 0 {
		return
	}
	params := map[protocol.Range]*ts.Node{}
	for i := uint(0); i < root.NamedChildCount(); i++ {
		fn := root.NamedChild(i)
		if fn.Kind() != "function_item" || rustAttribute(fn.PrevNamedSibling()) != nil {
			continue
		}
		id := fn.ChildByFieldName("name")
		if id != nil {
			params[b.span(id)] = fn.ChildByFieldName("parameters")
		}
	}
	for _, call := range b.calls {
		name := b.text(call.id)
		resolved, ok := call.scope.lookup(name)
		formal := params[resolved.span]
		if !ok || resolved.module != "" || formal == nil || b.exports[name] != resolved || call.args.NamedChildCount() != formal.NamedChildCount() {
			continue
		}
		for i := uint(0); i < call.args.NamedChildCount(); i++ {
			arg, parameter := call.args.NamedChild(i), formal.NamedChild(i)
			if arg.IsExtra() || parameter.IsExtra() {
				break
			}
			typ := parameter.ChildByFieldName("type")
			if typ == nil || typ.Kind() != "primitive_type" {
				continue
			}
			want := b.text(typ)
			var got string
			switch arg.Kind() {
			case "string_literal", "raw_string_literal":
				if !strings.HasPrefix(b.text(arg), "b") && !strings.HasPrefix(b.text(arg), "c") {
					got = "&str"
				}
			case "boolean_literal":
				got = "bool"
			case "char_literal":
				if !strings.HasPrefix(b.text(arg), "b") {
					got = "char"
				}
			case "integer_literal":
				if want == "bool" || want == "char" {
					got = "integer"
				}
			}
			if got != "" && got != want {
				b.problems = append(b.problems, protocol.Diagnostic{Range: b.span(arg), Severity: 1, Code: "rust.literalType", Source: "one-lsp", Message: fmt.Sprintf("%s expects %s, found %s", name, want, got)})
				if len(b.problems) >= 50 {
					return
				}
			}
		}
	}
}
