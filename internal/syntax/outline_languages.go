package syntax

import (
	"slices"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	ts "github.com/tree-sitter/go-tree-sitter"
)

// IndexedOutline uses the language index to distinguish declarations from
// ordinary expressions. Only the body ranges come from the syntax tree.
// LSP permits a flat result even when the client supports nesting. Fall back
// for the whole document if any indexed name has no reliable body.
func IndexedOutline(src []byte, grammar *ts.Language, lang string, indexed []protocol.SymbolInfo) ([]*protocol.DocumentSymbol, bool) {
	if grammar == nil || src == nil {
		return nil, false
	}
	names := make(map[protocol.Range]protocol.SymbolInfo, len(indexed))
	for _, sym := range indexed {
		names[sym.Location.Range] = sym
	}
	pos := Positions(src)
	span := func(n *ts.Node) protocol.Range {
		return protocol.Range{Start: pos(int(n.StartByte())), End: pos(int(n.EndByte()))}
	}
	items := make([]protocol.DocumentSymbol, 0, len(indexed))
	visitNamed(src, grammar, func(n *ts.Node) {
		if n.NamedChildCount() != 0 || n.IsMissing() {
			return
		}
		sym, ok := names[span(n)]
		if !ok {
			return
		}
		body := indexedDeclaration(n, lang, sym.Kind)
		if body == nil || body.HasError() {
			return
		}
		items = append(items, protocol.DocumentSymbol{
			Name: sym.Name, Kind: sym.Kind, Selection: sym.Location.Range, Range: span(body),
		})
		delete(names, sym.Location.Range)
	})
	if len(items) != len(indexed) {
		return nil, false
	}
	return protocol.SymbolTree(items), true
}

func indexedDeclaration(id *ts.Node, lang string, kind int) *ts.Node {
	switch lang {
	case "ruby":
		switch kind {
		case 2, 5:
			return declarationParent(id, "module", "class")
		case 6, 12:
			return declarationParent(id, "method", "singleton_method")
		default:
			return declarationParent(id, "assignment", "operator_assignment")
		}
	case "r":
		return declarationParent(id, "binary_operator")
	case "swift":
		return declarationParent(id, "class_declaration", "protocol_declaration",
			"typealias_declaration", "function_declaration", "property_declaration")
	case "powershell":
		return declarationParent(id, "function_statement", "assignment_expression", "script_parameter")
	case "sql":
		return declarationParent(id, "create_table", "column_definition")
	case "clojure":
		return declarationParent(id, "list_lit")
	case "elixir":
		// In def f(x), do: ... the inner call f(x) is only the head.
		if head := id.Parent(); head != nil && head.Kind() == "call" {
			id = head
		}
		return declarationParent(id, "call")
	case "julia":
		switch kind {
		case 2:
			return declarationParent(id, "module_definition")
		case 8:
			return declarationParent(id, "typed_expression")
		case 23:
			return declarationParent(id, "struct_definition", "primitive_definition", "abstract_definition")
		}
		body := declarationParent(id, "function_definition", "assignment", "const_statement", "global_statement", "local_statement")
		if body != nil && body.Kind() == "assignment" {
			if p := body.Parent(); p != nil {
				switch p.Kind() {
				case "const_statement", "global_statement", "local_statement":
					return p
				}
			}
		}
		return body
	}
	return nil
}

func declarationParent(id *ts.Node, kinds ...string) *ts.Node {
	for n := id.Parent(); n != nil; n = n.Parent() {
		if slices.Contains(kinds, n.Kind()) {
			return n
		}
	}
	return nil
}
