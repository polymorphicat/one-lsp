package lexical

import (
	"context"
	"slices"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	ts "github.com/tree-sitter/go-tree-sitter"
)

// A tag lives in a separate namespace from variables. A field is named
// by both its owner and its spelling. The dot cannot occur in a C identifier.
const cRecord = "\x00record"

func (b *builder) cTag(n *ts.Node) string {
	if n == nil {
		return ""
	}
	switch n.Kind() {
	case "struct_specifier", "union_specifier":
		if id := n.ChildByFieldName("name"); id != nil && id.Kind() == "type_identifier" {
			return strings.TrimSuffix(n.Kind(), "_specifier") + " " + b.text(id)
		}
	case "type_identifier":
		return "typedef " + b.text(n)
	}
	return ""
}

// A simple typedef can expose the same declaration under both a tag
// and an ordinary type name. Don't export tags shadowed in a local block.
func (b *builder) cRecordScope(n *ts.Node, decl, inner *scope) {
	if n.Kind() != "struct_specifier" && n.Kind() != "union_specifier" {
		return
	}
	tag := b.cTag(n)
	var alias string
	if parent := n.Parent(); parent != nil && parent.Kind() == "type_definition" {
		alias = b.cTag(parent.ChildByFieldName("declarator"))
	}
	if decl != b.top {
		for _, name := range []string{tag, alias} {
			if name != "" {
				decl.put(cRecord+name, binding{module: ambiguous})
			}
		}
		return
	}
	if tag == "" {
		tag, alias = alias, ""
	}
	if tag != "" {
		inner.put(cRecord, binding{name: tag, module: alias})
	}
}

func (b *builder) defineCField(s *scope, id *ts.Node) bool {
	owner := s.names[cRecord]
	if owner.name == "" {
		return false
	}
	key := owner.name + "." + b.text(id)
	b.define(id, s, 8, key)
	b.top.put(key, b.exports[key])
	if owner.module != "" {
		alias := owner.module + "." + b.text(id)
		if _, ok := b.exports[alias]; ok {
			b.exports[alias] = binding{module: ambiguous}
		} else {
			b.exports[alias] = b.exports[key]
		}
		b.top.put(alias, b.exports[alias])
	}
	return true
}

func (b *builder) cVariable(s *scope, n, d, id *ts.Node) {
	owner := b.cTag(n.ChildByFieldName("type"))
	if _, shadowed := s.lookup(cRecord + owner); owner == "" || shadowed {
		return
	}
	if d.Kind() == "init_declarator" {
		d = d.ChildByFieldName("declarator")
	}
	if d != nil && d.Kind() == "pointer_declarator" {
		owner = "*" + owner
		d = d.ChildByFieldName("declarator")
	}
	if d == nil || d.Id() != id.Id() {
		return
	}
	if b.cReceivers == nil {
		b.cReceivers = map[protocol.Range]string{}
	}
	b.cReceivers[b.span(id)] = owner
}

func (b *builder) cField(n *ts.Node, s *scope, ns string) {
	arg, field := n.ChildByFieldName("argument"), n.ChildByFieldName("field")
	b.native(arg, s, ns)
	if field == nil || field.Kind() != "field_identifier" {
		return
	}
	for arg != nil && arg.Kind() == "parenthesized_expression" {
		arg = arg.NamedChild(0)
	}
	// Leave possible C++ methods in .h to the existing dispatch pass.
	call := n.Parent() != nil && n.Parent().Kind() == "call_expression"
	if !call && arg != nil && arg.Kind() == "identifier" {
		v, ok := s.lookup(b.text(arg))
		owner, pointer := strings.CutPrefix(b.cReceivers[v.span], "*")
		arrow := b.text(n.ChildByFieldName("operator")) == "->"
		if ok && owner != "" && pointer == arrow {
			b.use(field, s, owner, b.text(field))
			return
		}
	}
	b.c.untyped = append(b.c.untyped, b.text(field))
}

// An unknown receiver in a translation unit that can see this field may
// hide a real use. Refuse a partial rename, even from the declaration.
func (idx *Index) safeCFieldRename(ctx context.Context, target *file, old, next string, read func(string) (string, error)) bool {
	related := idx.RelatedFiles(protocol.FilePath(target.uri))
	lookup := nativeLookup{Index: idx, edges: map[*file][]*file{}}
	for path, f := range idx.files {
		if ctx.Err() != nil {
			return false
		}
		if !related(path) {
			continue
		}
		if f.c != nil && !lookup.unknownCField(f, old, next) {
			continue
		}
		if !slices.Contains(lookup.headers(f), target) {
			continue
		}
		if f.c != nil {
			return false
		}
		// A C++ translation unit can also include a C header.
		text, err := read(f.uri)
		if err != nil || strings.Contains(text, old) || strings.Contains(text, next) {
			return false
		}
	}
	return true
}

func (idx nativeLookup) unknownCField(f *file, old, next string) bool {
	if slices.Contains(f.c.untyped, "*") || slices.Contains(f.c.untyped, old) || slices.Contains(f.c.untyped, next) {
		return true
	}
	checked := map[binding]bool{}
	for _, r := range f.refs {
		t := r.target
		if t.module != included || checked[t] {
			continue
		}
		_, leaf, member := strings.Cut(t.name, ".")
		if !member || leaf != old && leaf != next {
			continue
		}
		checked[t] = true
		if len(idx.nativeDefinitions(f, t, f.visibleImports(r.span.Start))) != 1 {
			return true
		}
	}
	return false
}
