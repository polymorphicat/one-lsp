package protocol

import "testing"

func TestIdentifierCursor(t *testing.T) {
	c := IdentifierCursor{Text: "😀一二 xyz\r\n   \n  xyz"}
	for _, tc := range []struct {
		span     Range
		spelling string
		start    int
	}{
		{Range{Position{0, 1}, Position{0, 2}}, "", 0}, // split a surrogate pair
		{Range{Position{0, 2}, Position{0, 4}}, "一二", 4},
		{Range{Position{0, 3}, Position{0, 4}}, "", 0}, // overlap
		{Range{Position{0, 5}, Position{0, 9}}, "", 0},
		{Range{Position{0, 5}, Position{0, 8}}, "xyz", 11},
		{Range{Position{0, 8}, Position{1, 0}}, "", 0},
		{Range{Position{2, 2}, Position{2, 5}}, "xyz", 22},
		{Range{Position{2, 5}, Position{2, 5}}, "", 0},
	} {
		got, start, ok := c.Read(tc.span)
		if got != tc.spelling || start != tc.start || ok != (tc.spelling != "") {
			t.Fatalf("range %+v: %q at %d (%t)", tc.span, got, start, ok)
		}
	}
}
