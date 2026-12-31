package syntax

import (
	"bytes"
	"strings"
	"unicode/utf16"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	ts "github.com/tree-sitter/go-tree-sitter"
)

// Calls and declarations are extracted independently. Linking the two is
// the responsibility of the regular definition provider for the language.
type Signature struct {
	Label      string      `json:"label"`
	Parameters []Parameter `json:"parameters"`
}
type Parameter struct {
	Label string `json:"label"`
}

// AtNode visits the smallest named node at offset. The callback may inspect
// the syntax tree but must not retain nodes beyond this call.
func AtNode(src []byte, grammar *ts.Language, offset int, visit func(*ts.Node)) {
	if grammar == nil || offset < 0 || offset >= len(src) {
		return
	}
	withTree(src, grammar, func(tree *ts.Tree) {
		n := tree.RootNode().NamedDescendantForByteRange(uint(offset), uint(offset+1))
		if n != nil {
			visit(n)
		}
	})
}

func withTree(src []byte, grammar *ts.Language, visit func(*ts.Tree)) {
	p := ts.NewParser()
	defer p.Close()
	if p.SetLanguage(grammar) != nil {
		return
	}
	var tree *ts.Tree
	if grammar.Inner == bashGrammar.Inner {
		tree = ParseShell(p, src)
	} else {
		tree = p.Parse(src, nil)
	}
	if tree == nil {
		return
	}
	defer tree.Close()
	visit(tree)
}

// Call returns the name token and the argument index. Count only direct
// commas, so strings, comments, lambdas and nested calls are not separators.
func Call(src []byte, grammar *ts.Language, p protocol.Position) (protocol.Position, int, bool) {
	off, ok := protocol.Offset(string(src), p)
	if !ok || off == 0 {
		return protocol.Position{}, 0, false
	}
	var name protocol.Position
	active := 0
	found := false
	AtNode(src, grammar, off-1, func(n *ts.Node) {
		for ; n != nil; n = n.Parent() {
			parent := n.Parent()
			switch n.Kind() {
			case "arguments", "argument_list", "value_arguments":
				if n.ChildCount() == 0 || n.Child(0).Kind() != "(" {
					return
				}
			case "call_expression":
				// Zig includes the opening parenthesis and arguments directly
				// under the call. Other grammars wrap them in an argument list.
				if n.ChildCount() < 2 || n.Child(1).Kind() != "(" || int(n.Child(1).EndByte()) > off {
					continue
				}
				parent = n
			default:
				continue
			}
			last := n.Child(n.ChildCount() - 1)
			if last.Kind() == ")" && !last.IsMissing() && int(last.EndByte()) <= off {
				continue
			}
			if parent == nil {
				return
			}
			id := parent.ChildByFieldName("name")
			if parent.Kind() == "argument_part" {
				id = dartCallee(parent.Parent())
			}
			if parent.Kind() == "const_object_expression" || parent.Kind() == "new_expression" {
				id = n.PrevNamedSibling()
				if id != nil && id.Kind() == "type_arguments" {
					id = id.PrevNamedSibling()
				}
			}
			if id == nil {
				id = parent.ChildByFieldName("function")
			}
			if id == nil {
				id = n.PrevNamedSibling()
			}
			for id != nil {
				switch id.Kind() {
				case "identifier", "type_identifier", "name", "field_identifier", "property_identifier", "simple_identifier":
					start := int(id.StartByte())
					line := bytes.LastIndexByte(src[:start], '\n') + 1
					name = protocol.Position{Line: uint32(id.StartPosition().Row), Character: uint32(len(utf16.Encode([]rune(string(src[line:start])))))}
					found = true
					for i := uint(0); i < n.ChildCount(); i++ {
						child := n.Child(i)
						if int(child.EndByte()) > off {
							break
						}
						if child.Kind() == "," {
							active++
						}
					}
					return
				case "field_access", "safe_navigation_expression", "safe_chain_dot_expression", "dot_index_expression", "method_index_expression", "member_expression", "member_access_expression", "field_expression", "qualified_identifier", "navigation_expression", "attribute":
					if id.NamedChildCount() == 0 {
						return
					}
					id = id.NamedChild(id.NamedChildCount() - 1)
				default:
					return
				}
			}
			return
		}
	})
	return name, active, found
}

// SignatureAt only accepts the name of the declaration itself. In particular,
// a reference to a local or parameter must not show its enclosing function.
func SignatureAt(src []byte, grammar *ts.Language, p protocol.Position) *Signature {
	off, ok := protocol.Offset(string(src), p)
	if !ok {
		return nil
	}
	var sig *Signature
	AtNode(src, grammar, off, func(n *ts.Node) {
		if n.Kind() == "identifier" && int(n.StartByte()) == off {
			if sig = luaSignature(src, n); sig != nil {
				return
			}
		}
		for ; n != nil; n = n.Parent() {
			var id *ts.Node
			switch n.Kind() {
			case "function_declaration", "function_definition", "method_declaration", "method_definition", "function_item", "constructor_declaration":
				id = n.ChildByFieldName("name")
			case "function_declarator":
				id = n.ChildByFieldName("declarator")
			default:
				continue
			}
			if id == nil || int(id.StartByte()) != off {
				return
			}
			params := n.ChildByFieldName("parameters")
			body := n.ChildByFieldName("body")
			for i := uint(0); i < n.NamedChildCount(); i++ {
				child := n.NamedChild(i)
				switch child.Kind() {
				case "function_value_parameters":
					params = child
				case "parameters":
					if params == nil {
						params = child
					}
				case "function_body":
					body = child
				}
			}
			begin, end := n.StartByte(), n.EndByte()
			if n.Kind() == "function_declarator" {
				if parent := n.Parent(); parent != nil && (parent.Kind() == "function_definition" || parent.Kind() == "declaration") {
					begin = parent.StartByte()
				}
			}
			if body != nil {
				end = body.StartByte()
			}
			if end <= begin || end-begin > 4096 {
				return
			}
			label := strings.TrimSpace(string(src[begin:end]))
			label = strings.TrimSpace(strings.TrimRight(label, "=;:"))
			if label == "" {
				return
			}
			sig = &Signature{Label: label, Parameters: []Parameter{}}
			if params == nil {
				return
			}
			for i := uint(0); i < params.NamedChildCount(); i++ {
				param := params.NamedChild(i)
				if strings.Contains(param.Kind(), "comment") || param.EndByte() > end {
					continue
				}
				arg := string(src[param.StartByte():param.EndByte()])
				if arg == "void" && params.NamedChildCount() == 1 {
					continue
				}
				sig.Parameters = append(sig.Parameters, Parameter{arg})
			}
			return
		}
	})
	return sig
}
