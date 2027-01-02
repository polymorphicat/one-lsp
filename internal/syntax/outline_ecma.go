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

type parameterOwner struct {
	constructor protocol.Position
	container   protocol.Position
}

// Resolve the class that actually declares a parameter property. A directly
// assigned class already has an outline entry for its binding. An unbound
// anonymous class has no such parent, so leave its properties in its own
// constructor even when it is nested inside another class or constructor.
func (o *outline) classContainer(method *ts.Node) *ts.Node {
	class := method.Parent().Parent() // isTSConstructor checked the class body.
	if class == nil || class.HasError() {
		return nil
	}
	name := declaredName(class, o.lang)
	if class.Kind() != "class" {
		return name
	}
	if parent := class.Parent(); parent != nil {
		switch parent.Kind() {
		case "variable_declarator", "public_field_definition", "pair":
			return declaredName(parent, o.lang)
		}
	}
	if name != nil {
		o.add(name, 5, class.StartByte(), class.EndByte(), 0, "")
	}
	return name
}

func (o *outline) addParameterProperties(method, constructor *ts.Node) {
	params := method.ChildByFieldName("parameters")
	if params == nil {
		return
	}
	var owner *parameterOwner
	var lookedUp bool
	for i := uint(0); i < params.NamedChildCount(); i++ {
		param := params.NamedChild(i)
		if !isParameterProperty(param) {
			continue
		}
		id := param.ChildByFieldName("pattern")
		if id == nil || id.Kind() != "identifier" {
			continue
		}
		if !lookedUp {
			lookedUp = true
			if container := o.classContainer(method); container != nil {
				owner = &parameterOwner{constructor: o.pos(int(constructor.StartByte())), container: o.pos(int(container.StartByte()))}
			}
		}
		o.add(id, 7, param.StartByte(), param.EndByte(), 0, "")
		if owner == nil {
			continue
		}
		if o.parameterProperties == nil {
			o.parameterProperties = make(map[protocol.Position]*parameterOwner)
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
func (o *outline) liftParameterProperties(nodes []*protocol.DocumentSymbol, parent *protocol.DocumentSymbol) []*protocol.DocumentSymbol {
	for i := len(nodes) - 1; i >= 0; i-- {
		node := nodes[i]
		node.Children = o.liftParameterProperties(node.Children, node)
		if node.Kind != 9 || parent == nil {
			continue
		}
		var props []*protocol.DocumentSymbol
		node.Children = slices.DeleteFunc(node.Children, func(child *protocol.DocumentSymbol) bool {
			owner := o.parameterProperties[child.Selection.Start]
			if owner == nil || owner.constructor != node.Selection.Start || owner.container != parent.Selection.Start {
				return false
			}
			props = append(props, child)
			return true
		})
		nodes = slices.Insert(nodes, i+1, props...)
	}
	return nodes
}
