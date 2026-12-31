package lexical

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	"github.com/polymorphicat/one-lsp/internal/syntax"
	ts "github.com/tree-sitter/go-tree-sitter"
)

// Namespace lookup alone can only prove an ordinary static call. For
// an instance member, RenameSites requires a separate dispatch check.
func safeNamespaceTarget(f *file, span protocol.Range, text string, offset int) bool {
	member := slices.ContainsFunc(f.outline, func(s symbol) bool {
		return s.span == span && (s.kind == 6 || s.kind == 7)
	})
	if !member {
		return true
	}
	src := []byte(text)
	allowed := false
	syntax.AtNode(src, Grammar(protocol.FilePath(f.uri)), offset, func(id *ts.Node) {
		allowed = ordinaryStaticMethod(id.Parent(), src, f.lang == "csharp")
	})
	return allowed
}

func ordinaryStaticMethod(method *ts.Node, src []byte, csharp bool) bool {
	if method == nil || method.Kind() != "method_declaration" {
		return false
	}
	for parent := method.Parent(); parent != nil; parent = parent.Parent() {
		if parent.Kind() == "interface_declaration" || parent.Kind() == "trait_declaration" {
			return false
		}
	}
	static := false
	for i := uint(0); i < method.NamedChildCount(); i++ {
		child := method.NamedChild(i)
		switch child.Kind() {
		case "static_modifier":
			static = true
		case "modifier":
			switch child.Utf8Text(src) {
			case "static":
				static = true
			case "abstract", "virtual", "override", "new":
				return false
			}
		case "parameter_list":
			if csharp && extensionReceiver(child.NamedChild(0), src) {
				return false
			}
		}
	}
	return static
}

// C# extension methods can be called like instance methods.
func extensionReceiver(first *ts.Node, src []byte) bool {
	if first == nil {
		return false
	}
	for j := uint(0); j < first.ChildCount(); j++ {
		if first.Child(j).Utf8Text(src) == "this" {
			return true
		}
	}
	return false
}

// A C function can have separate index identities for its prototype in a
// header and its definition in a translation unit. Link the two only for a
// single, included prototype with the same simple declarator. Avoid merging
// overloads, unrelated internal-linkage functions or names from another root.
func (idx *Index) nativeRenameGroup(ctx context.Context, def protocol.Location, old, name string, read func(string) (string, error)) ([]protocol.Location, error) {
	path := protocol.FilePath(def.URI)
	target := idx.files[path]
	group := []protocol.Location{def}
	if !idx.knownNativeRename(ctx, target, old, name) {
		return nil, fmt.Errorf("unresolved preprocessor condition may use %q or %q", old, name)
	}
	if cppSource(path) && idx.cppImplicitUse(ctx, target, old, name) {
		return nil, fmt.Errorf("cannot verify implicit C++ calls to %q", old)
	}
	if target.c != nil {
		for _, sym := range target.outline {
			if sym.kind == 8 && sym.span == def.Range {
				if !idx.safeCFieldRename(ctx, target, old, name, read) {
					return nil, fmt.Errorf("cannot verify all uses of field %q", old)
				}
				return group, nil
			}
		}
	}
	if !slices.ContainsFunc(target.outline, func(s symbol) bool {
		return s.span == def.Range && s.name == old && s.kind == 12
	}) {
		return group, nil
	}
	related := idx.RelatedFiles(path)
	for other, f := range idx.files {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if f == target || !related(other) {
			continue
		}
		_, collision := f.exports[name]
		candidate, ok := f.exports[old]
		if !collision && !ok {
			continue
		}
		if target.c != nil && target.c.heads[old].internal {
			if !idx.isolatedCFunction(ctx, target, old, name) {
				return nil, fmt.Errorf("cannot establish separate translation units for %q", old)
			}
			return group, nil
		}
		if collision {
			return nil, fmt.Errorf("conflicting native declaration of %q", name)
		}
		if len(group) > 1 || candidate.module != "" || !linkedPrototype(idx, target, def.Range, f, candidate.span, read) {
			return nil, fmt.Errorf("cannot verify all native declarations of %q", old)
		}
		group = append(group, protocol.Location{URI: f.uri, Range: candidate.span})
	}
	return group, nil
}

func linkedPrototype(idx *Index, a *file, first protocol.Range, b *file, second protocol.Range, read func(string) (string, error)) bool {
	if a.c != nil && b.c != nil {
		name, head := cFunctionAt(a, first)
		other, h := cFunctionAt(b, second)
		if name == "" || name != other || head.body == h.body {
			return false
		}
		if !head.body {
			a, b, second, head = b, a, first, h
		}
		proto, ok := idx.cPrototype(a, name, head)
		return ok && proto.URI == b.uri && proto.Range == second
	}
	lookup := nativeLookup{Index: idx}
	if !slices.Contains(lookup.headers(a), b) {
		a, b, first, second = b, a, second, first
		if !slices.Contains(lookup.headers(a), b) {
			return false
		}
	}
	def := freeFunctionHead(a, first, "function_definition", read)
	return def != "" && def == freeFunctionHead(b, second, "declaration", read)
}

func freeFunctionHead(f *file, span protocol.Range, kind string, read func(string) (string, error)) string {
	text, err := read(f.uri)
	if err != nil {
		return ""
	}
	offset, ok := protocol.Offset(text, span.Start)
	if !ok {
		return ""
	}
	src := []byte(text)
	head := ""
	syntax.AtNode(src, Grammar(protocol.FilePath(f.uri)), offset, func(id *ts.Node) {
		d := id.Parent()
		if d == nil || d.Kind() != "function_declarator" {
			return
		}
		n := d.Parent()
		if n == nil || n.Kind() != kind || n.Parent() == nil || n.Parent().Kind() != "translation_unit" {
			return
		}
		if n.ChildByFieldName("type") == nil || n.ChildByFieldName("type").StartByte() != n.StartByte() {
			return
		}
		head = strings.Join(strings.Fields(text[n.StartByte():d.EndByte()]), " ")
	})
	return head
}
