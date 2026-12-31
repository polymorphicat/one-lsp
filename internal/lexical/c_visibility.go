package lexical

import (
	"sort"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	ts "github.com/tree-sitter/go-tree-sitter"
)

// In C, tags occupy a namespace separate from functions, objects and
// typedefs. Keep the final component searchable by reverse include lookup.
const cTagPrefix = "\x00tag:"

func cTagKey(kind, name string) string {
	return cTagPrefix + strings.TrimSuffix(kind, "_specifier") + "." + name
}

// Unqualified C++ type names can denote records declared in shared .h
// headers. A C caller must supply the tag keyword or use an actual typedef.
func nativeExport(caller, header *file, name string) (binding, bool) {
	if target, ok := header.exports[name]; ok || caller.lang != "cpp" || header.c == nil {
		return target, ok
	}
	var hit binding
	found := false
	for _, kind := range []string{"struct", "union", "enum"} {
		if t, ok := header.exports[cTagKey(kind, name)]; ok {
			if found {
				return binding{module: ambiguous}, true
			}
			hit, found = t, true
		}
	}
	return hit, found
}

// The import prefix is a property of the reference, not a global choice
// for this file. Transitive includes are complete once the header returns.
func (f *file) visibleImports(at protocol.Position) int {
	if f.nativeDirectives == nil || len(f.includeLines) == 0 {
		return len(f.imports)
	}
	return sort.Search(len(f.includeLines), func(i int) bool { return f.includeLines[i] >= at.Line })
}

// Undefinition affects subsequent uses. Keep the original declaration
// and all preceding references at their source positions.
func (b *builder) nativeUndef(n *ts.Node) {
	if strings.TrimSpace(strings.TrimPrefix(b.text(n.ChildByFieldName("directive")), "#")) != "undef" {
		return
	}
	arg := n.ChildByFieldName("argument")
	if arg == nil {
		return
	}
	match := singleIdentifier.FindStringSubmatchIndex(b.text(arg))
	if match == nil {
		return
	}
	name := b.text(arg)[match[2]:match[3]]
	if b.unknownC {
		b.pending = append(b.pending, name)
		b.top.put(name, binding{module: ambiguous})
		b.exports[name] = binding{module: ambiguous}
		return
	}
	if existing, ok := b.top.names[name]; ok {
		macro := false
		for _, decl := range b.outline {
			if decl.kind == 14 && decl.name == name && (decl.span == existing.span || existing.module == ambiguous) {
				macro = true
				break
			}
		}
		if !macro {
			return
		}
		delete(b.exports, name)
	}
	span := b.span(arg)
	span.Start.Character += uint32(match[2])
	span.End = span.Start
	span.End.Character += uint32(len(name))
	b.recordUse(use{span: span, scope: b.top, name: name})
	b.top.put(name, binding{module: ambiguous})
}
