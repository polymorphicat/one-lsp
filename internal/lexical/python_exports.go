package lexical

import (
	"slices"
	"strings"

	ts "github.com/tree-sitter/go-tree-sitter"
)

// Keep imported __all__ lists symbolic. A package can build its public API
// from submodules whose current contents are only available at query time.
// An absent list follows Python's default underscore rule. An unsupported
// expression has a list with nil names and disables star expansion.
type pyExports struct {
	names   map[string]bool
	sources []binding
}

func (b *builder) pyAll(rhs *ts.Node, extend bool) {
	if !extend {
		b.py.all = &pyExports{names: make(map[string]bool)}
	}
	start := len(b.uses)
	if b.py.all == nil || b.py.all.names == nil || !b.pyExportTerms(rhs, 0) {
		b.uses = b.uses[:start]
		b.py.all = &pyExports{}
	}
}

func (b *builder) pyExportTerms(n *ts.Node, depth int) bool {
	if n == nil || n.HasError() || depth >= 32 {
		return false
	}
	list := b.py.all
	switch n.Kind() {
	case "parenthesized_expression":
		return n.NamedChildCount() == 1 && b.pyExportTerms(n.NamedChild(0), depth+1)
	case "binary_operator":
		return b.text(n.ChildByFieldName("operator")) == "+" &&
			b.pyExportTerms(n.ChildByFieldName("left"), depth+1) &&
			b.pyExportTerms(n.ChildByFieldName("right"), depth+1)
	case "identifier", "attribute":
		name := b.text(n)
		source, ok := b.top.lookup(name)
		if n.Kind() == "attribute" {
			source, ok = b.pyNamedType(name, b.top)
		}
		if !ok || source.module == "" || source.name != "__all__" || len(list.sources) >= 32 {
			return false
		}
		list.sources = append(list.sources, source)
		return true
	case "tuple", "list":
		if n.NamedChildCount()+uint(len(list.names)) > 4096 {
			return false
		}
		// __all__ describes the finished module even when the list comes
		// before the declarations or imports it names.
		final := &scope{parent: b.top}
		for i := uint(0); i < n.NamedChildCount(); i++ {
			entry := n.NamedChild(i)
			if entry.IsExtra() {
				continue
			}
			text := b.text(entry)
			if entry.Kind() != "string" || len(text) < 3 || text[0] != text[len(text)-1] || (text[0] != '\'' && text[0] != '"') || strings.ContainsAny(text[1:len(text)-1], "\\'\"") {
				return false
			}
			name := text[1 : len(text)-1]
			list.names[name] = true
			// Only the string content is a reference, excluding quotes.
			b.use(entry.NamedChild(1), final, name, "")
		}
		return true
	}
	return false
}

// For completion, collect the lists once per star import, not per member.
// Never mutate an imported file, or retain its resolved exports on disk.
type pyExportLists []*pyExports

func (q *pyLookup) exportLists(f *file, lists pyExportLists) pyExportLists {
	if f == nil || f.py == nil || f.py.all == nil || slices.Contains(lists, f.py.all) {
		return lists
	}
	all := f.py.all
	lists = append(lists, all)
	for _, source := range all.sources {
		if q.budget <= 0 {
			break
		}
		d := q.resolve(f, source)
		if d.file != nil && d.file.py != nil && d.file.py.all != nil && d.file.exports["__all__"].span == d.span {
			lists = q.exportLists(d.file, lists)
		}
	}
	return lists
}

func (lists pyExportLists) public(name string) bool {
	if lists == nil {
		return !strings.HasPrefix(name, "_")
	}
	for _, list := range lists {
		if list.names[name] {
			return true
		}
	}
	return false
}
