package syntax

import (
	"bytes"
	ts "github.com/tree-sitter/go-tree-sitter"
)

// A macro's input is syntax, not proof that the macro generated an item.
// Cover complete braced item lists in item position only. Input symbols
// remain local to the outline, explicitly marked, never used for binding.
func (o *outline) macroInput(n *ts.Node) {
	p := n.Parent()
	if p == nil || (p.Kind() != "source_file" && p.Kind() != "declaration_list") || n.HasError() || n.NamedChildCount() < 2 {
		return
	}
	arg := n.NamedChild(n.NamedChildCount() - 1)
	if arg.Kind() != "token_tree" || arg.EndByte() <= arg.StartByte()+2 {
		return
	}
	start, end := arg.StartByte(), arg.EndByte()-1
	if o.src[start] != '{' || o.src[end] != '}' {
		return
	}
	start++
	withTree(o.itemSource(arg, start, end), o.grammar, func(tree *ts.Tree) {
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
			if declarationKind(child, o.lang) == 0 {
				return
			}
		}
		// A second descent into token trees could reparse the same bytes
		// repeatedly. One pass keeps the total input linear.
		walkNamed(tree, func(node *ts.Node) { o.visit(node, start, "macro input") })
	})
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
func (o *outline) itemSource(arg *ts.Node, start, end uint) []byte {
	var copyOfInput []byte
	for i := uint(2); i < arg.ChildCount(); i++ {
		if arg.Child(i).Kind() != ">" || arg.Child(i-1).Kind() != "<" || arg.Child(i-2).Utf8Text(o.src) != "impl" {
			continue
		}
		if copyOfInput == nil {
			copyOfInput = bytes.Clone(o.src[start:end])
		}
		copyOfInput[arg.Child(i-1).StartByte()-start] = ' '
		copyOfInput[arg.Child(i).StartByte()-start] = ' '
	}
	if copyOfInput != nil {
		return copyOfInput
	}
	return o.src[start:end]
}
