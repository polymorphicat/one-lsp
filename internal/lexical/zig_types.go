package lexical

import (
	"strconv"

	ts "github.com/tree-sitter/go-tree-sitter"
)

// Operations on a static path. No source URI or instantiated type is cached.
const (
	zigSlice    = "[]"
	zigElement  = "[i]"
	zigTypeVar  = "$"
	zigArgument = "?"
	zigTuple    = "#"
	zigStd      = "@std"
)

func zigStepIndex(kind string, i int) string {
	return kind + strconv.Itoa(i)
}

// The grammar attaches [] to the first identifier in []pkg.Type. Apply
// collection depth to the qualified type after walking its member references.
func (z *zigScanner) typePath(n *ts.Node, s zigScope) string {
	return zigCollectionPath(n, z.walk(n, s, ""))
}

func zigCollectionPath(n *ts.Node, path string) string {
	for n != nil && path != "" {
		switch n.Kind() {
		case "field_expression":
			n = n.ChildByFieldName("object")
		case "error_union_type":
			n = n.ChildByFieldName("ok")
		case "slice_type", "array_type", "pointer_type", "nullable_type", "parenthesized_expression":
			if n.Kind() == "slice_type" || n.Kind() == "array_type" {
				path = zigAppend(path, zigSlice)
			}
			if n.NamedChildCount() == 0 {
				return ""
			}
			n = n.NamedChild(n.NamedChildCount() - 1)
		default:
			return path
		}
	}
	return path
}

func (z *zigScanner) parameters(list *ts.Node, s zigScope, sig *zigSignature) {
	if list == nil {
		return
	}
	for i := uint(0); i < list.NamedChildCount(); i++ {
		param := list.NamedChild(i)
		if param.IsExtra() {
			continue
		}
		typ := param.ChildByFieldName("type")
		raw := z.text(typ)
		var path string
		if zigContainerKind(typ) != 0 && zigTupleFields(typ) == nil {
			path = z.inlineType(typ, s)
		} else {
			path = z.typePath(typ, s)
		}
		local := zigAppend(path, zigInstance)
		if sig.factory && raw == "type" && zigChild(param, "comptime") != nil {
			local = zigStepIndex(zigTypeVar, len(sig.params))
		}
		z.local(param.ChildByFieldName("name"), s, local)
		sig.params = append(sig.params, raw)
		sig.types = append(sig.types, path)
	}
}

// Inline parameter types and type arguments each have a private namespace.
// This keeps captures from different anonymous unions independent.
func (z *zigScanner) inlineType(n *ts.Node, s zigScope) string {
	child := s.child()
	child.owner = zigStepIndex(zigAnonymous, int(n.StartByte()))
	z.container(n, child)
	return child.owner
}

// Tuple fields carry a name expression and no ":" type annotation.
// Mixed or named fields must not be interpreted as positional results.
func zigTupleFields(n *ts.Node) []*ts.Node {
	for n != nil {
		switch n.Kind() {
		case "error_union_type":
			n = n.ChildByFieldName("ok")
		case "nullable_type":
			n = n.NamedChild(0)
		case "struct_declaration":
			var fields []*ts.Node
			for i := uint(0); i < n.NamedChildCount(); i++ {
				field := n.NamedChild(i)
				if field.IsExtra() {
					continue
				}
				if field.Kind() != "container_field" || field.ChildByFieldName("type") != nil {
					return nil
				}
				fields = append(fields, field.ChildByFieldName("name"))
			}
			return fields
		default:
			return nil
		}
	}
	return nil
}

func (z *zigScanner) destructure(n *ts.Node, s zigScope) {
	s.destructuring = true
	source := z.walk(zigInit(n), s, "")
	slot := 0
	for i := uint(0); i < n.ChildCount(); i++ {
		child := n.Child(i)
		switch child.Kind() {
		case "=":
			return
		case ",":
			slot++
		case "const", "var":
			z.local(child.NextNamedSibling(), s, zigAppend(source, zigStepIndex(zigTuple, slot)))
		}
	}
}

// Keep substitutions only where a type expression or alias may consume them.
// Calls in statement position need no additional storage.
func zigMayConstructType(n *ts.Node, s zigScope) bool {
	parent := n.Parent()
	for steps := 0; parent != nil && steps < 64; steps++ {
		switch parent.Kind() {
		case "function_declaration", "container_field", "parameter":
			return true
		case "variable_declaration":
			return zigVariable(parent) != nil
		case "return_expression":
			return s.resultType == "type"
		case "field_expression", "call_expression", "nullable_type", "error_union_type", "pointer_type", "array_type", "slice_type", "parenthesized_expression", "try_expression":
			parent = parent.Parent()
		default:
			return false
		}
	}
	return false
}

func (z *zigScanner) call(n *ts.Node, s zigScope, expected string) string {
	fn := n.ChildByFieldName("function")
	if fn == nil {
		return ""
	}
	path := z.walk(fn, s, expected)
	retain := path != "" && zigMayConstructType(n, s)
	var args []string
	slot := 0
	for i := uint(0); i < n.ChildCount(); i++ {
		arg := n.Child(i)
		if arg.Id() == fn.Id() || arg.IsExtra() {
			continue
		}
		switch arg.Kind() {
		case "(", ")":
			continue
		case ",":
			slot++
			continue
		}
		hint := ""
		switch arg.Kind() {
		case "call_expression", "field_expression", "anonymous_struct_initializer", "try_expression", "parenthesized_expression":
			hint = zigAppend(path, zigStepIndex(zigArgument, slot))
		}
		var value string
		if retain && slot < maxCallArgs && zigContainerKind(arg) != 0 && zigTupleFields(arg) == nil {
			value = z.inlineType(arg, s)
		} else {
			value = z.walk(arg, s, hint)
		}
		if retain && value != "" && slot < maxCallArgs {
			for len(args) <= slot {
				args = append(args, "")
			}
			args[slot] = zigCollectionPath(arg, value)
		}
	}
	z.callLiterals(n, fn)
	step := zigCall
	if len(args) > 0 {
		step = z.pathList(zigCall, args)
	}
	return zigAppend(path, step)
}
