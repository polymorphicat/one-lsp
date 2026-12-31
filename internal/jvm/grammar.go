package jvm

import "sync"

// Tree-sitter's node kinds and field IDs belong to a grammar. Cache these
// small immutable tables, never trees or nodes. The string-based field API
// otherwise allocates and frees a C string for every child lookup.
type grammarInfo struct {
	kinds  []string
	fields map[string]uint16
}

func grammarTable(extension string) func() *grammarInfo {
	return sync.OnceValue(func() *grammarInfo {
		lang := Grammar(extension)
		table := &grammarInfo{
			kinds:  make([]string, lang.NodeKindCount()),
			fields: make(map[string]uint16, lang.FieldCount()),
		}
		for i := range table.kinds {
			table.kinds[i] = lang.NodeKindForId(uint16(i))
		}
		for i := uint32(1); i <= lang.FieldCount(); i++ {
			table.fields[lang.FieldNameForId(uint16(i))] = uint16(i)
		}
		return table
	})
}

var (
	javaInfo   = grammarTable(".java")
	kotlinInfo = grammarTable(".kt")
	groovyInfo = grammarTable(".groovy")
	scalaInfo  = grammarTable(".scala")
)

func (f *file) grammar() *grammarInfo {
	switch {
	case f.kotlin:
		return kotlinInfo()
	case f.groovy:
		return groovyInfo()
	case f.scala:
		return scalaInfo()
	default:
		return javaInfo()
	}
}

func (b *builder) kind(n *node) string {
	id := n.KindId()
	if int(id) >= len(b.grammarInfo.kinds) {
		return n.Kind() // e.g. ERROR in an incomplete document
	}
	return b.grammarInfo.kinds[id]
}

func (b *builder) field(n *node, name string) *node {
	return n.ChildByFieldId(b.grammarInfo.fields[name])
}
