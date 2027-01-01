package lexical

import (
	"strings"

	ts "github.com/tree-sitter/go-tree-sitter"
)

const luaSingleEntry = "\x00lua-single-entry"

// If the runtime key selects an entry at all, a module returning one
// literal entry has a unique owner. Do not infer the key's actual value.
func (l *luaPass) dictionaryRead(n, field *ts.Node, s *scope) *luaValue {
	table := l.visit(n.ChildByFieldName("table"), s)
	index := l.visit(field, s)
	if l.guarded != 0 || table == nil || !luaImported(table.link) || table.link.name != "" || index == nil || index.link.module != qualified {
		return nil
	}
	if !strings.Contains(index.link.name, ".") || strings.ContainsAny(index.link.name, "()\x00") {
		return nil
	}
	return &luaValue{link: binding{module: table.link.module, name: luaSingleEntry}}
}

// Keep registry and table writes conservative even in deferred functions
// parsed after the read.
func (l *luaPass) finishDictionaries(root *ts.Node) {
	if l.registryChanged || len(l.writtenImports) > 0 {
		for i, r := range l.refs {
			if (l.registryChanged || l.writtenImports[r.target.module]) && strings.HasPrefix(r.target.name, luaSingleEntry+".") {
				l.refs[i].target = binding{module: ambiguous}
			}
		}
	}
	if l.file.partial {
		return
	}
	var table *ts.Node
	for i, count := uint(0), root.NamedChildCount(); i < count; i++ {
		n := root.NamedChild(i)
		if n.IsExtra() || n.Kind() == "variable_declaration" {
			continue
		}
		if n.Kind() != "return_statement" || n.NamedChildCount() != 1 || n.NamedChild(0).NamedChildCount() != 1 || table != nil {
			return
		}
		table = n.NamedChild(0).NamedChild(0)
	}
	if table == nil || table.Kind() != "table_constructor" || table.NamedChildCount() != 1 {
		return
	}
	entry := table.NamedChild(0)
	name, value := entry.ChildByFieldName("name"), entry.ChildByFieldName("value")
	if name == nil || name.Kind() != "identifier" || entry.Child(0).Kind() == "[" || value == nil || value.Kind() != "table_constructor" {
		return
	}
	// Reject computed keys, duplicates and inherited or injected members.
	for i, count := uint(0), value.NamedChildCount(); i < count; i++ {
		item := value.NamedChild(i)
		key, fn := item.ChildByFieldName("name"), item.ChildByFieldName("value")
		if key == nil || key.Kind() != "identifier" || item.Child(0).Kind() == "[" || fn == nil || fn.Kind() != "function_definition" || l.reassigned[l.span(key)] {
			return
		}
	}
	l.exports[luaSingleEntry] = binding{module: qualified, name: l.text(name)}
}
