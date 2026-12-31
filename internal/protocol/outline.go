package protocol

import "slices"

// DocumentSymbol keeps the editable declaration separate from the name token.
// Workspace symbols and jump targets continue to use the token's location.
type DocumentSymbol struct {
	Name      string            `json:"name"`
	Detail    string            `json:"detail,omitempty"`
	Kind      int               `json:"kind"`
	Range     Range             `json:"range"`
	Selection Range             `json:"selectionRange"`
	Children  []*DocumentSymbol `json:"children,omitempty"`
}

// SymbolTree groups declarations by containment. Members of an equal span
// (e.g. two variables in one declaration) are siblings, never parent and child.
// The input is a fresh slice for one document. No node is retained by the index.
func SymbolTree(symbols []DocumentSymbol) []*DocumentSymbol {
	slices.SortStableFunc(symbols, func(a, b DocumentSymbol) int {
		if n := Compare(a.Range.Start, b.Range.Start); n != 0 {
			return n
		}
		return Compare(b.Range.End, a.Range.End)
	})
	roots := make([]*DocumentSymbol, 0)
	var parents []*DocumentSymbol
	for i := range symbols {
		node := &symbols[i]
		if node.Name == "" || Compare(node.Selection.Start, node.Selection.End) >= 0 ||
			Compare(node.Range.Start, node.Selection.Start) > 0 || Compare(node.Range.End, node.Selection.End) < 0 {
			continue
		}
		for len(parents) > 0 {
			parent := parents[len(parents)-1]
			if node.Range != parent.Range && Compare(node.Range.End, parent.Range.End) <= 0 {
				break
			}
			parents = parents[:len(parents)-1]
		}
		if len(parents) == 0 {
			roots = append(roots, node)
		} else {
			parent := parents[len(parents)-1]
			parent.Children = append(parent.Children, node)
		}
		// Bound JSON nesting on generated or incomplete sources.
		if len(parents) < 96 {
			parents = append(parents, node)
		}
	}
	return roots
}
