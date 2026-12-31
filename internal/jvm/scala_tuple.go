package jvm

// A tuple-producing match may have different result types in each branch.
// Save references, not inferred names, so changing a case class in another
// file immediately invalidates a previously unanimous answer.
const maxScalaTupleEntries = 128

type scalaTuple struct {
	width  int
	values []*reference
}

// Collect only explicit tuples and, in an extractor, Some(tuple) and None.
// Unknown branches make the result opaque. A partial set is never sufficient.
func (b *builder) scalaTupleRows(n *node, table *scalaTuple, extractor bool, depth int) bool {
	if n == nil || depth >= maxDepth {
		return false
	}
	if b.kind(n) == "match_expression" {
		body := b.field(n, "body")
		if body == nil || body.NamedChildCount() == 0 {
			return false
		}
		for i := uint(0); i < body.NamedChildCount(); i++ {
			c := body.NamedChild(i)
			if c.IsExtra() {
				continue
			}
			if b.kind(c) != "case_clause" || !b.scalaTupleRows(b.field(c, "body"), table, extractor, depth+1) {
				return false
			}
		}
		return true
	}
	if extractor {
		if b.kind(n) == "identifier" && b.text(n) == "None" {
			return true
		}
		if b.kind(n) != "call_expression" || b.text(b.field(n, "function")) != "Some" {
			return false
		}
		args := b.field(n, "arguments")
		if args == nil || args.NamedChildCount() != 1 {
			return false
		}
		n = args.NamedChild(0)
	}
	if b.kind(n) != "tuple_expression" {
		return false
	}
	width := int(n.NamedChildCount())
	if width < 2 || width+len(table.values) > maxScalaTupleEntries || table.width != 0 && table.width != width {
		return false
	}
	table.width = width
	for i := 0; i < width; i++ {
		table.values = append(table.values, b.expression(n.NamedChild(uint(i))))
	}
	return true
}

func (b *builder) scalaTupleResult(n *node, targets []*symbol) {
	var t scalaTuple
	extractor := len(targets) == 1 && targets[0] != nil && targets[0].callable()
	if !b.scalaTupleRows(n, &t, extractor, 0) || t.width == 0 || !extractor && len(targets) != t.width {
		return
	}
	if b.scalaTuples == nil {
		b.scalaTuples = make(map[*symbol]scalaTuple)
	}
	if extractor {
		b.scalaTuples[targets[0]] = t
		return
	}
	for i, s := range targets {
		if s == nil {
			continue
		}
		column := scalaTuple{width: 1}
		for j := i; j < len(t.values); j += t.width {
			column.values = append(column.values, t.values[j])
		}
		b.scalaTuples[s] = column
	}
}

func (idx *Index) scalaTupleType(s *symbol, index, count, depth int) string {
	t, ok := s.file.scalaTuples[s]
	if !ok || t.width != count || index < 0 || index >= count || depth >= maxDepth {
		return ""
	}
	var result string
	for j := index; j < len(t.values); j += count {
		actual := idx.scalaTupleElement(s.file, t.values[j], depth+1)
		if actual == "" || result != "" && result != actual {
			return ""
		}
		result = actual
	}
	return result
}

// Restrict branch proofs to typed locals, a member on a typed local and
// ordinary case fields. In particular, do not follow cyclic tuple values.
func (idx *Index) scalaTupleElement(f *file, r *reference, depth int) string {
	if r == nil || r.arity() >= 0 {
		return ""
	}
	base := r
	if r.qualified {
		base = r.receiver
	}
	if base == nil || base.qualified || base.arity() >= 0 {
		return ""
	}
	s := f.local(base.name, base.span.Start)
	if s == nil {
		return ""
	}
	if s.typ != "" {
		if !r.qualified {
			return idx.scalaReceiverType(s, depth)
		}
		targets := idx.resolve(f, r, depth)
		if len(targets) == 1 && targets[0].typ != "" {
			return idx.scalaReceiverType(targets[0], depth)
		}
		return ""
	}
	if p, ok := f.patterns[s]; ok && !r.qualified && p.constructor != "" {
		path := idx.scalaTypeIn(s, p.constructor, depth+1)
		if path != "" && len(idx.scalaMember(f, path, "unapply", -1, true, map[string]bool{})) == 0 {
			return idx.scalaCaseField(s, p, path, depth+1)
		}
	}
	return ""
}
