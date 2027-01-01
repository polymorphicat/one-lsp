package syntax

import (
	"bytes"
	ts "github.com/tree-sitter/go-tree-sitter"
)

func (o *outline) macroInput(n *ts.Node) {
	rustMacroItems(o.src, n, func(tree *ts.Tree, arg *ts.Node) {
		walkNamed(tree, func(node *ts.Node) { o.visit(node, arg.StartByte()+1, "macro input") })
	})
}

// A macro's input is syntax, not proof that the macro generated an item.
// Cover complete braced item lists in item position only. Input symbols
// are explicitly marked and never used for binding.
func rustMacroItems(src []byte, n *ts.Node, visit func(*ts.Tree, *ts.Node)) {
	p := n.Parent()
	if p == nil || (p.Kind() != "source_file" && p.Kind() != "declaration_list") || n.HasError() || n.NamedChildCount() < 2 {
		return
	}
	arg := n.NamedChild(n.NamedChildCount() - 1)
	if arg.Kind() != "token_tree" || arg.EndByte() <= arg.StartByte()+2 {
		return
	}
	start, end := arg.StartByte(), arg.EndByte()-1
	if src[start] != '{' || src[end] != '}' {
		return
	}
	start++
	withTree(rustItemSource(src, arg, start, end), n.Language(), func(tree *ts.Tree) {
		root := tree.RootNode()
		if root.HasError() {
			return
		}
		for i := uint(0); i < root.NamedChildCount(); i++ {
			child := root.NamedChild(i)
			switch child.Kind() {
			case "inner_attribute_item", "attribute_item", "line_comment", "block_comment", "impl_item", "use_declaration", "extern_crate_declaration", "macro_invocation":
				continue
			}
			if declarationKind(child, "rust") == 0 {
				return
			}
		}
		// A second descent into token trees could reparse the same bytes
		// repeatedly. One pass keeps the total input linear.
		visit(tree, arg)
	})
}

// RustMembers visits the direct members of file-level declarations. The
// enclosing argument is non-nil only for literal items inside a macro.
// Nodes from that temporary parse must not escape the callback.
func RustMembers(src []byte, root *ts.Node, visit func(string, *ts.Node, int, *ts.Node)) {
	for i := uint(0); i < root.NamedChildCount(); i++ {
		item := root.NamedChild(i)
		if item.Kind() != "macro_invocation" {
			rustMembers(src, item, nil, visit)
			continue
		}
		rustMacroItems(src, item, func(tree *ts.Tree, arg *ts.Node) {
			body := tree.RootNode()
			for j := uint(0); j < body.NamedChildCount(); j++ {
				rustMembers(src[arg.StartByte()+1:], body.NamedChild(j), arg, visit)
			}
		})
	}
}

func rustMembers(src []byte, item, arg *ts.Node, visit func(string, *ts.Node, int, *ts.Node)) {
	var owner *ts.Node
	switch item.Kind() {
	case "impl_item":
		owner = item.ChildByFieldName("type")
		if owner != nil && owner.Kind() == "generic_type" {
			owner = owner.ChildByFieldName("type")
		}
	case "trait_item", "struct_item", "enum_item", "union_item":
		owner = item.ChildByFieldName("name")
	default:
		return
	}
	body := item.ChildByFieldName("body")
	if owner == nil || owner.IsMissing() || owner.HasError() || body == nil {
		return
	}
	container := owner.Utf8Text(src)
	if arg != nil {
		container += " (macro input)"
	}
	for i := uint(0); i < body.NamedChildCount(); i++ {
		child := body.NamedChild(i)
		id := child.ChildByFieldName("name")
		if id == nil || id.IsMissing() || child.HasError() {
			continue
		}
		kind := declarationKind(child, "rust")
		switch child.Kind() {
		case "function_item":
			kind = 6
		case "associated_type":
			kind = 26
		}
		if kind != 0 {
			visit(container, id, kind, arg)
		}
	}
}

// A derive can be the only source location of an implementation. Expose
// the attribute token at that location without inventing a method body.
func (o *outline) derive(n *ts.Node) {
	if n.HasError() || n.NamedChildCount() != 1 {
		return
	}
	attr := n.NamedChild(0)
	if attr.Kind() != "attribute" || attr.NamedChildCount() < 2 {
		return
	}
	id := attr.NamedChild(0)
	args := attr.ChildByFieldName("arguments")
	if id.Utf8Text(o.src) != "derive" || args == nil {
		return
	}
	for i := uint(0); i < args.NamedChildCount(); i++ {
		token := args.NamedChild(i)
		if token.Kind() != "identifier" {
			continue
		}
		if next := token.NextSibling(); next != nil && next.Kind() == "::" {
			continue
		}
		// All entries describe the same source attribute, with distinct
		// selections. The attribute cannot be edited as a generated method.
		o.add(token, 20, n.StartByte(), n.EndByte(), 0, "derive attribute")
	}
}

// Macro matchers often take impl<$($generic:ident),*>. With no parameters
// the invocation can have an empty list even though ordinary Rust impls
// cannot. Blank just that pair of top-level tokens, preserving byte offsets.
// String literals, comments and nested bodies never match this pattern.
func rustItemSource(src []byte, arg *ts.Node, start, end uint) []byte {
	var copyOfInput []byte
	for i := uint(2); i < arg.ChildCount(); i++ {
		if arg.Child(i).Kind() != ">" || arg.Child(i-1).Kind() != "<" || arg.Child(i-2).Utf8Text(src) != "impl" {
			continue
		}
		if copyOfInput == nil {
			copyOfInput = bytes.Clone(src[start:end])
		}
		copyOfInput[arg.Child(i-1).StartByte()-start] = ' '
		copyOfInput[arg.Child(i).StartByte()-start] = ' '
	}
	if copyOfInput != nil {
		return copyOfInput
	}
	return src[start:end]
}
