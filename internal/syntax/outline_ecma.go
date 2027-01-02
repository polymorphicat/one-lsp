package syntax

import (
	"slices"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	ts "github.com/tree-sitter/go-tree-sitter"
)

func ecmaVariableKind(keyword *ts.Node) int {
	if keyword != nil && keyword.Kind() == "const" {
		return 14
	}
	return 13
}

// The declaration span belongs to one binding element. Follow the value of
// an alias and the left of a default, leaving keys and initializers alone.
func (o *outline) ecmaBinding(element *ts.Node, kind int) {
	for n := element; n != nil; {
		switch n.Kind() {
		case "identifier", "shorthand_property_identifier_pattern":
			o.add(n, kind, element.StartByte(), element.EndByte(), 0, "")
			return
		case "array_pattern", "object_pattern":
			for i := uint(0); i < n.NamedChildCount(); i++ {
				o.ecmaBinding(n.NamedChild(i), kind)
			}
			return
		case "pair_pattern":
			n = n.ChildByFieldName("value")
		case "assignment_pattern", "object_assignment_pattern":
			n = n.ChildByFieldName("left")
		case "rest_pattern":
			n = n.Child(n.ChildCount() - 1)
		default:
			return
		}
	}
}

func (o *outline) isTSConstructor(method, name *ts.Node) bool {
	if name.Kind() != "property_identifier" || name.Utf8Text(o.src) != "constructor" ||
		method.Parent().Kind() != "class_body" {
		return false
	}
	for i := uint(0); i < method.ChildCount(); i++ {
		switch method.Child(i).Kind() {
		case "abstract", "static", "get", "set", "async", "*":
			return false
		}
	}
	return true
}

func (o *outline) addParameterProperties(params, constructor *ts.Node) {
	owner := o.pos(int(constructor.StartByte()))
	for i := uint(0); i < params.NamedChildCount(); i++ {
		param := params.NamedChild(i)
		if !isParameterProperty(param) {
			continue
		}
		id := param.ChildByFieldName("pattern")
		if id == nil || id.Kind() != "identifier" {
			continue
		}
		o.add(id, 7, param.StartByte(), param.EndByte(), 0, "")
		if o.parameterProperties == nil {
			o.parameterProperties = make(map[protocol.Position]protocol.Position)
		}
		o.parameterProperties[o.pos(int(id.StartByte()))] = owner
	}
}

func isParameterProperty(param *ts.Node) bool {
	if param.Kind() != "required_parameter" && param.Kind() != "optional_parameter" {
		return false
	}
	for i := uint(0); i < param.ChildCount(); i++ {
		switch param.Child(i).Kind() {
		case "accessibility_modifier", "override_modifier", "readonly":
			return true
		}
	}
	return false
}

// A parameter property lies inside the constructor's range, but belongs
// to the class. Keep the constructor's ordinary locals and its full range.
func (o *outline) liftParameterProperties(nodes []*protocol.DocumentSymbol) []*protocol.DocumentSymbol {
	for i := len(nodes) - 1; i >= 0; i-- {
		node := nodes[i]
		node.Children = o.liftParameterProperties(node.Children)
		if node.Kind != 9 {
			continue
		}
		var props []*protocol.DocumentSymbol
		node.Children = slices.DeleteFunc(node.Children, func(child *protocol.DocumentSymbol) bool {
			// An anonymous class can put one constructor directly under
			// another. Only lift a property out of its own constructor.
			if owner, ok := o.parameterProperties[child.Selection.Start]; !ok || owner != node.Selection.Start {
				return false
			}
			props = append(props, child)
			return true
		})
		nodes = slices.Insert(nodes, i+1, props...)
	}
	return nodes
}
