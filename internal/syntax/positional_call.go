package syntax

import (
	"strings"
	"unicode/utf16"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	ts "github.com/tree-sitter/go-tree-sitter"
)

func parenthesized(src []byte, n *ts.Node) bool {
	return n.EndByte() >= n.StartByte()+2 && src[n.StartByte()] == '(' && src[n.EndByte()-1] == ')'
}

// PositionalCall only accepts an ordinary parenthesized call. Commas are
// counted directly beneath its argument list, including R's named commas.
// The count includes the current slot so a missing parameter is never
// silently attributed to the last formal parameter.
func PositionalCall(src []byte, grammar *ts.Language, lang string, p protocol.Position) (name protocol.Position, active, count int, ok bool) {
	off, valid := protocol.Offset(string(src), p)
	if !valid || off == 0 {
		return
	}
	AtNode(src, grammar, off-1, func(n *ts.Node) {
		for ; n != nil; n = n.Parent() {
			if strings.Contains(n.Kind(), "comment") || n.IsError() {
				return
			}
			switch n.Kind() {
			case "arguments", "argument_list", "value_arguments":
			default:
				continue
			}
			if int(n.EndByte()) <= off {
				continue
			}
			if n.HasError() || !parenthesized(src, n) {
				return
			}
			id := positionalCallee(src, lang, n)
			if id == nil {
				return
			}
			count = 1
			for i := uint(0); i < n.ChildCount(); i++ {
				child := n.Child(i)
				switch child.Kind() {
				case ",", "comma":
					count++
					if int(child.EndByte()) <= off {
						active++
					}
				case "argument": // R permits matching a formal by name or forwarding ...
					value := child.ChildByFieldName("value")
					if value == nil || value.Kind() == "dots" || child.ChildByFieldName("name") != nil {
						return
					}
				case "value_argument":
					if child.ChildByFieldName("name") != nil {
						return
					}
				case ";", "pair", "keywords", "assignment", "splat_expression",
					"splat_argument", "hash_splat_argument", "block_argument", "forward_argument":
					return
				}
			}
			point, start := id.StartPosition(), id.StartByte()
			name.Line = uint32(point.Row)
			for _, r := range string(src[start-point.Column : start]) {
				name.Character += uint32(utf16.RuneLen(r))
			}
			ok = true
			return
		}
	})
	return
}

func positionalCallee(src []byte, lang string, args *ts.Node) *ts.Node {
	call := args.Parent()
	if call == nil || call.HasError() || args.NextNamedSibling() != nil {
		return nil
	}
	var id *ts.Node
	switch lang {
	case "ruby":
		if call.Kind() == "call" {
			id = call.ChildByFieldName("method")
		}
	case "r", "elixir":
		if call.Kind() != "call" {
			return nil
		}
		if lang == "r" {
			id = call.ChildByFieldName("function")
		} else {
			id = call.ChildByFieldName("target")
			if id != nil && id.Kind() == "dot" {
				id = id.ChildByFieldName("right")
			}
		}
		// Pipelines insert an argument. A def head in Elixir also looks
		// like a call, but its arguments are parameter declarations.
		for n := call.Parent(); n != nil; n = n.Parent() {
			if n.Kind() == "binary_operator" {
				if op := n.ChildByFieldName("operator"); op != nil && strings.ContainsAny(op.Utf8Text(src), "|%") {
					return nil
				}
			}
			if n.Kind() == "arguments" && n.Parent() != nil {
				if fn := n.Parent().ChildByFieldName("target"); fn != nil {
					switch fn.Utf8Text(src) {
					case "def", "defp":
						if n.NamedChild(0).Id() == call.Id() {
							return nil
						}
					}
				}
			}
		}
	case "julia":
		if call.Kind() != "call_expression" {
			return nil
		}
		if parent := call.Parent(); parent != nil {
			switch parent.Kind() {
			case "signature", "where_expression", "typed_expression":
				return nil
			case "assignment":
				if parent.NamedChild(0).Id() == call.Id() {
					return nil
				}
			}
		}
		id = args.PrevNamedSibling()
		if id != nil && id.Kind() == "field_expression" && id.NamedChildCount() != 0 {
			id = id.NamedChild(id.NamedChildCount() - 1)
		}
	case "swift":
		if parent := call.Parent(); call.Kind() != "call_suffix" || parent == nil || parent.Kind() != "call_expression" || parent.HasError() {
			return nil
		}
		id = call.PrevNamedSibling()
		if id != nil && id.Kind() == "navigation_expression" && id.NamedChildCount() != 0 {
			suffix := id.NamedChild(id.NamedChildCount() - 1)
			id = suffix.ChildByFieldName("suffix")
		}
	}
	if id == nil || (id.Kind() != "identifier" && id.Kind() != "simple_identifier") {
		return nil
	}
	return id
}

// Return only parameter labels copied from simple, positional declarations.
// Destructuring, defaults, variadics and keyword parameters still get hover.
func positionalParameters(src []byte, lang string, decl, last *ts.Node) []Parameter {
	params := last
	switch lang {
	case "swift":
		params = decl
		header := string(src[decl.StartByte():last.EndByte()])
		if strings.Contains(header, "=") || strings.Contains(header, "...") {
			return nil
		}
	case "julia":
		if params.Kind() == "signature" {
			params = params.NamedChild(0)
		}
		if params == nil || params.Kind() != "call_expression" || params.NamedChildCount() < 2 {
			return nil
		}
		params = params.NamedChild(1)
		if params.Kind() != "argument_list" || strings.Contains(params.Utf8Text(src), ";") {
			return nil
		}
	case "elixir":
		params = params.NamedChild(1)
	case "ruby", "r":
		if !parenthesized(src, params) {
			return nil
		}
	default:
		return nil
	}
	var out []Parameter
	for i := uint(0); i < params.NamedChildCount(); i++ {
		child := params.NamedChild(i)
		switch lang {
		case "r":
			if child.Kind() == "comma" {
				continue
			}
			name := child.ChildByFieldName("name")
			if name == nil || name.Kind() != "identifier" || child.ChildByFieldName("default") != nil {
				return nil
			}
		case "swift":
			if child.Kind() != "parameter" {
				continue
			}
			if label := child.ChildByFieldName("external_name"); label == nil || label.Utf8Text(src) != "_" {
				return nil
			}
		default:
			if child.Kind() != "identifier" {
				return nil
			}
		}
		out = append(out, Parameter{Label: child.Utf8Text(src)})
	}
	return out
}
