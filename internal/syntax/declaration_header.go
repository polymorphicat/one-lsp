package syntax

import (
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	ts "github.com/tree-sitter/go-tree-sitter"
)

// DeclarationSignature returns a contiguous excerpt of the actual declaration.
// Require the precise indexed name, never just an enclosing declaration.
func DeclarationSignature(src []byte, grammar *ts.Language, lang string, span protocol.Range) *Signature {
	text := string(src)
	start, ok := protocol.Offset(text, span.Start)
	end, valid := protocol.Offset(text, span.End)
	if !ok || !valid || start >= end {
		return nil
	}
	var sig *Signature
	AtNode(src, grammar, start, func(id *ts.Node) {
		if int(id.StartByte()) != start || int(id.EndByte()) != end || id.IsMissing() || id.HasError() {
			return
		}
		decl, last := declarationHead(src, lang, id)
		if decl == nil || last == nil || decl.HasError() || last.HasError() {
			return
		}
		from, to := int(decl.StartByte()), int(last.EndByte())
		if from <= start && end <= to && to-from <= 4096 {
			sig = &Signature{
				Label:      strings.TrimSpace(string(src[from:to])),
				Parameters: positionalParameters(src, lang, decl, last),
			}
		}
	})
	return sig
}

func declarationHead(src []byte, lang string, id *ts.Node) (*ts.Node, *ts.Node) {
	p := id.Parent()
	if p == nil {
		return nil, nil
	}
	is := func(n *ts.Node) bool { return n != nil && n.Id() == id.Id() }
	first := func(n *ts.Node) bool {
		return n != nil && n.NamedChildCount() > 0 && n.NamedChild(0).Id() == p.Id()
	}
	throughParams := func(kind string) (*ts.Node, *ts.Node) {
		if next := id.NextNamedSibling(); next != nil && next.Kind() == kind {
			return p, next
		}
		return p, id
	}
	switch lang {
	case "ruby":
		if (p.Kind() == "method" || p.Kind() == "singleton_method") && is(p.ChildByFieldName("name")) {
			return throughParams("method_parameters")
		}
	case "r":
		if p.Kind() == "binary_operator" && is(p.ChildByFieldName("lhs")) {
			op, fn := p.ChildByFieldName("operator"), p.ChildByFieldName("rhs")
			if op == nil || fn == nil || fn.Kind() != "function_definition" {
				break
			}
			switch op.Utf8Text(src) {
			case "<-", "=":
				return p, fn.ChildByFieldName("parameters")
			}
		}
	case "swift":
		if p.Kind() == "function_declaration" && is(p.ChildByFieldName("name")) {
			if body := p.ChildByFieldName("body"); body != nil {
				return p, body.PrevSibling()
			}
		}
	case "sql":
		if p.Kind() == "object_reference" && is(p.ChildByFieldName("name")) {
			if table := p.Parent(); table != nil && table.Kind() == "create_table" {
				return table, p
			}
		}
	case "powershell":
		if p.Kind() == "function_statement" && id.Kind() == "function_name" {
			return throughParams("function_parameter_declaration")
		}
	case "perl":
		if p.Kind() == "subroutine_declaration_statement" && is(p.ChildByFieldName("name")) {
			return throughParams("signature")
		}
	case "elixir":
		if p.Kind() == "call" && is(p.ChildByFieldName("target")) {
			// Without parentheses "def f x, do: x" includes the body
			// in the same arguments node as the parameters.
			if params := id.NextNamedSibling(); params == nil || params.Kind() != "arguments" || !parenthesized(src, params) {
				break
			}
			args := p.Parent()
			if !first(args) || args.Kind() != "arguments" {
				break
			}
			if decl := args.Parent(); decl != nil && decl.Kind() == "call" {
				if head := decl.ChildByFieldName("target"); head != nil {
					switch head.Utf8Text(src) {
					case "def", "defp":
						return decl, p
					}
				}
			}
		}
	case "haskell":
		if is(p.ChildByFieldName("name")) {
			switch p.Kind() {
			case "signature":
				return p, p
			case "function":
				return p, p.ChildByFieldName("patterns")
			}
		}
	case "julia":
		if p.Kind() == "call_expression" && is(p.NamedChild(0)) {
			if head := p.Parent(); first(head) {
				switch head.Kind() {
				case "signature":
					if fn := head.Parent(); fn != nil && fn.Kind() == "function_definition" {
						return fn, head
					}
				case "assignment":
					return head, p
				}
			}
		}
	case "clojure":
		if p.Kind() == "sym_lit" && is(p.ChildByFieldName("name")) {
			form := p.Parent()
			if form == nil || form.Kind() != "list_lit" || form.NamedChildCount() < 3 || form.NamedChild(1).Id() != p.Id() {
				break
			}
			if args := form.NamedChild(2); args.Kind() == "vec_lit" {
				switch form.NamedChild(0).Utf8Text(src) {
				case "defn", "defn-":
					return form, args
				}
			}
		}
	}
	return nil, nil
}
