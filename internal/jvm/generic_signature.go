package jvm

// Generic bases are sparse. Keep the arguments aligned with the erased
// bases used for ordinary lookup, including any non-generic superclass.
type generics struct {
	params []string
	bases  [][]string
}

func (f *file) setGenerics(s *symbol, g generics) {
	if f.generics == nil {
		f.generics = make(map[*symbol]generics)
	}
	f.generics[s] = g
}

func (b *builder) baseArguments(s *symbol, args *node) {
	if args == nil || args.HasError() || len(s.bases) > 64 {
		return
	}
	var names []string
	for i, count := uint(0), args.NamedChildCount(); i < count; i++ {
		arg := args.NamedChild(i)
		if arg.IsExtra() {
			continue
		}
		if len(names) == 128 {
			return
		}
		// Keep unsupported argument positions, e.g. arrays, unbound.
		var name string
		switch b.kind(arg) {
		case "type_identifier", "scoped_type_identifier", "generic_type":
			if !b.scala || b.kind(arg) == "type_identifier" {
				name = typeName(b.text(arg))
			}
		}
		names = append(names, name)
	}
	g := b.generics[s]
	for len(g.bases) < len(s.bases) {
		g.bases = append(g.bases, nil)
	}
	g.bases[len(s.bases)-1] = names
	b.setGenerics(s, g)
}
