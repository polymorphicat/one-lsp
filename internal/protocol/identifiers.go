package protocol

// IdentifierCursor converts ordered, disjoint UTF-16 identifier ranges to byte
// offsets in one pass, even for many references on a single minified line.
type IdentifierCursor struct {
	Text   string
	pos    Position
	offset int
}

// Read returns the exact spelling and its starting byte offset. A failed
// lookup leaves the cursor unchanged.
func (c *IdentifierCursor) Read(span Range) (string, int, bool) {
	if Compare(span.Start, c.pos) < 0 || span.Start.Line != span.End.Line || span.End.Character <= span.Start.Character {
		return "", 0, false
	}
	rel := span.Start
	rel.Line -= c.pos.Line
	if rel.Line == 0 {
		rel.Character -= c.pos.Character
	}
	n, ok := Offset(c.Text[c.offset:], rel)
	if !ok {
		return "", 0, false
	}
	start := c.offset + n
	size, ok := Offset(c.Text[start:], Position{Character: span.End.Character - span.Start.Character})
	if !ok {
		return "", 0, false
	}
	c.offset, c.pos = start+size, span.End
	return c.Text[start:c.offset], start, true
}
