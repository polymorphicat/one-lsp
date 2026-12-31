package lexical

import (
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	ts "github.com/tree-sitter/go-tree-sitter"
)

// Snapshot the local names visible at the cursor. Do not let declarations
// later in this block leak into a completion result.
type luaCompletion struct {
	at      protocol.Position
	visible []string
	source  binding
}

func (l *luaPass) offer(id *ts.Node, s *scope, target binding) {
	q := l.luaQuery
	if q == nil {
		return
	}
	span := l.span(id)
	if !span.Contains(q.at) && span.End != q.at {
		return
	}
	q.source = target
	for st := s; st != nil; st = st.parent {
		for key := range st.names {
			q.visible = append(q.visible, key)
		}
	}
}

func (idx *Index) completeLua(f *file, text, prefix string, end int, at protocol.Position, load func(string)) []protocol.Completion {
	if prefix == "" {
		before := text[:end]
		if !strings.HasSuffix(before, ".") && !strings.HasSuffix(before, ":") {
			return nil
		}
		text = text[:end] + "_" + text[end:]
	}
	b, err := idx.scanTreeAt(protocol.FilePath(f.uri), []byte(text), &at)
	if err != nil || b.luaQuery == nil {
		return nil
	}
	q := b.luaQuery
	out := suggestions{prefix: prefix, seen: map[string]bool{}}
	for _, name := range q.visible {
		out.add(name, "local", 1)
	}
	imported := idx.imported
	if load != nil {
		imported = idx.loadModule(load)
	}
	from, link := f, q.source
	for depth := 0; depth < 16 && link.module != "" && link.module != qualified; depth++ {
		dep := imported(from, link.module)
		if dep == nil {
			break
		}
		prefix := link.name
		if prefix != "" {
			prefix += "."
		}
		for name := range dep.exports {
			if label, ok := strings.CutPrefix(name, prefix); ok && !strings.ContainsAny(label, "()") {
				out.add(label, link.module, 5)
			}
		}
		next, ok := luaForwarded(dep, link.name)
		if !ok {
			break
		}
		from, link = dep, next
	}
	return out.sorted()
}
