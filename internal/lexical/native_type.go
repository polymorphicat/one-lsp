package lexical

import (
	"context"
	"path/filepath"
	"slices"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	"github.com/polymorphicat/one-lsp/internal/syntax"
	ts "github.com/tree-sitter/go-tree-sitter"
)

// NativeTypeDefinition follows a value's binding and then the type token
// in that declaration. Looking up both from their original positions
// preserves shadowing, qualified names, C tag namespaces and include order.
// Keep no syntax nodes or inferred cross-file bindings in the index.
func (idx *Index) NativeTypeDefinition(ctx context.Context, uri string, at protocol.Position, read func(string) []byte) []protocol.Location {
	path := protocol.FilePath(uri)
	f := idx.files[path]
	if f == nil || f.nativeDirectives == nil || f.partial || ctx != nil && ctx.Err() != nil {
		return nil
	}
	var defs []protocol.Location
	if cppSource(path) {
		if result, ok := idx.CPPQuery(ctx, uri, at, "textDocument/declaration", false, read); ok {
			defs = result.Locations
		} else {
			defs = idx.Definition(uri, at)
		}
	} else {
		defs = idx.Definition(uri, at)
	}
	if len(defs) != 1 || defs[0].Range == (protocol.Range{}) {
		return nil
	}
	loc := defs[0]
	path = protocol.FilePath(loc.URI)
	f = idx.files[path]
	if f == nil || f.partial || f.nativeDirectives == nil || ctx != nil && ctx.Err() != nil {
		return nil
	}
	src := read(path)
	if len(src) == 0 || len(src) > 4<<20 {
		return nil
	}
	p := ts.NewParser()
	defer p.Close()
	if p.SetLanguage(Grammar(path)) != nil {
		return nil
	}
	tree, active := idx.parseTree(p, src, f.lang, path)
	if tree == nil {
		return nil
	}
	if filepath.Ext(path) == ".h" {
		tree = parseHeader(p, tree, active)
	}
	defer tree.Close()
	nodeAt := func(at protocol.Position) *ts.Node {
		off, ok := protocol.Offset(string(src), at)
		if !ok || off >= len(src) {
			return nil
		}
		return tree.RootNode().NamedDescendantForByteRange(uint(off), uint(off+1))
	}
	id := nodeAt(loc.Range.Start)
	if id == nil || id.HasError() || unknownNativeCondition(id, active, nil) {
		return nil
	}
	typ := declaredNativeType(id)
	if typ == nil || typ.HasError() || typ.IsMissing() {
		return nil
	}
	pos := syntax.Positions(src)(int(typ.StartByte()))
	if f.lang == "cpp" {
		if hit, handled := idx.cppFeatureDefinition(ctx, f, pos, read); handled {
			if hit.URI == "" {
				return nil
			}
			return []protocol.Location{hit}
		}
	}
	hits := idx.Definition(loc.URI, pos)
	if len(hits) != 1 || ctx != nil && ctx.Err() != nil {
		return nil
	}
	// An arbitrary same-named variable or function is not a type, even
	// when the grammar recovered the spelling as a type identifier.
	if hits[0].URI == loc.URI {
		if name := nodeAt(hits[0].Range.Start); name != nil && name.Kind() == "type_identifier" {
			return hits
		}
	} else if dst := idx.files[protocol.FilePath(hits[0].URI)]; dst != nil && !dst.partial && slices.ContainsFunc(dst.outline, func(sym symbol) bool {
		return sym.kind == 5 && sym.span == hits[0].Range
	}) {
		return hits
	}
	return nil
}

func declaredNativeType(id *ts.Node) *ts.Node {
	var typ *ts.Node
	for n := id.Parent(); n != nil && typ == nil; n = n.Parent() {
		switch n.Kind() {
		case "qualified_identifier", "pointer_declarator", "reference_declarator", "init_declarator", "array_declarator", "function_declarator":
			continue
		case "class_specifier", "struct_specifier", "union_specifier", "enum_specifier":
			return n.ChildByFieldName("name")
		case "parameter_declaration", "optional_parameter_declaration", "declaration", "field_declaration", "function_definition", "type_definition", "alias_declaration":
			typ = n.ChildByFieldName("type")
			if typ == nil || n.HasError() {
				return nil
			}
		default:
			return nil
		}
	}
	for typ != nil {
		switch typ.Kind() {
		case "type_descriptor":
			typ = typ.ChildByFieldName("type")
		case "class_specifier", "struct_specifier", "union_specifier", "enum_specifier", "qualified_identifier", "template_type":
			typ = typ.ChildByFieldName("name")
		case "type_identifier":
			return typ
		default:
			return nil
		}
	}
	return nil
}
