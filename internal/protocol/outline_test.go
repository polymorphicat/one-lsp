package protocol

import "testing"

func TestSymbolTreeRejectsInvalidSpansAndGroupsEqualRanges(t *testing.T) {
	span := func(l, r uint32) Range { return Range{Start: Position{Character: l}, End: Position{Character: r}} }
	roots := SymbolTree([]DocumentSymbol{
		{Name: "a", Range: span(3, 11), Selection: span(3, 4)},
		{Name: "outer", Range: span(0, 15), Selection: span(0, 1)},
		{Name: "bad", Range: span(1, 2), Selection: span(8, 9)},
		{Name: "b", Range: span(3, 11), Selection: span(5, 6)},
		{Name: "empty", Range: span(12, 14), Selection: span(12, 12)},
	})
	if len(roots) != 1 || roots[0].Name != "outer" || len(roots[0].Children) != 2 ||
		roots[0].Children[0].Name != "a" || roots[0].Children[1].Name != "b" {
		t.Fatalf("wrong symbol tree %+v", roots)
	}
}
