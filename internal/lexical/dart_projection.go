package lexical

import (
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	ts "github.com/tree-sitter/go-tree-sitter"
)

// A projection describes the containers around a type. The consuming
// expression must unwrap every layer using operators supported by that layer.
// For example, await alone cannot turn a Future<List<Item>> into an Item.
type dartProjection struct {
	layers string
	elem   binding
}

func (d *dartScanner) setProjection(id *ts.Node, s *scope, p dartProjection) {
	if d.dart.projections == nil {
		d.dart.projections = make(map[protocol.Range]dartProjection)
	}
	span := d.span(id)
	d.types[span] = s
	d.dart.projections[span] = p
}

// A function alias contributes its return type only when invoked.
func (d *dartScanner) callbackAlias(n, id *ts.Node, s *scope) {
	fn := dartChild(n, "function_type")
	if fn == nil || dartChild(n, "type_parameters") != nil || dartChild(fn, "type_parameters") != nil {
		return
	}
	out := d.typePath(fn, dartChild(fn, "parameter_type_list"))
	if out == "" || out == "dynamic" {
		return
	}
	p := dartProjection{layers: "()", elem: binding{name: out}}
	if args := dartChild(fn, "type_arguments"); args != nil {
		inner, ok := d.genericLayers(out, args)
		if !ok {
			return
		}
		p.layers += "." + inner.layers
		p.elem = inner.elem
	}
	d.setProjection(id, s, p)
}

func dartContainerArity(typ string) int {
	switch typ {
	case "Map":
		return 2
	case "List", "Set", "Iterable", "Future", "FutureOr":
		return 1
	}
	return 0
}

func (d *dartScanner) projection(id *ts.Node, typ string) (dartProjection, bool) {
	if dartContainerArity(strings.TrimSuffix(typ, "?")) == 0 {
		return dartProjection{}, false
	}
	parent := id.Parent()
	var args *ts.Node
	switch parent.Kind() {
	case "initialized_identifier", "static_final_declaration":
		args = dartPrev(parent.Parent())
		if args != nil && args.Kind() == "nullable_type" {
			args = dartPrev(args)
		}
	default:
		args = dartChild(parent, "type_arguments")
		if args != nil && args.StartByte() > id.StartByte() {
			return dartProjection{}, false
		}
	}
	return d.genericLayers(typ, args)
}

// A projected Map uses the value type. Unrecognized generics and malformed
// type arguments do not gain the members of their last type argument.
func (d *dartScanner) genericLayers(typ string, args *ts.Node) (dartProjection, bool) {
	var p dartProjection
	for depth := 0; depth < 6; depth++ {
		typ = strings.TrimSuffix(typ, "?")
		last := dartElementArg(args, dartContainerArity(typ))
		if last == nil {
			break
		}
		if depth != 0 {
			p.layers += "."
		}
		p.layers += typ
		if last.Kind() == "type_arguments" {
			outer := dartPrev(last)
			if outer == nil || outer.Kind() != "type_identifier" || dartQualified(outer) {
				break
			}
			args, typ = last, d.text(outer)
			continue
		}
		if last.Kind() != "type_identifier" {
			break
		}
		p.elem.name = d.text(last)
		if dartQualified(last) {
			p.elem.name = d.text(last.PrevNamedSibling()) + "." + p.elem.name
		}
		return p, true
	}
	return dartProjection{}, false
}

func dartElementArg(args *ts.Node, arity int) *ts.Node {
	if arity == 0 || args == nil || args.Kind() != "type_arguments" || args.HasError() {
		return nil
	}
	var last *ts.Node
	count := 1
	for i := uint(0); i < args.ChildCount(); i++ {
		child := args.Child(i)
		if child.Kind() == "," {
			count++
			last = nil
			continue
		}
		if child.IsNamed() && !child.IsExtra() && child.Kind() != "nullable_type" {
			last = child
		}
	}
	if count != arity {
		return nil
	}
	return last
}

func (p dartProjection) shadowed(s *scope) bool {
	for layer := range strings.SplitSeq(p.layers, ".") {
		if _, ok := s.lookup(layer); ok {
			return true
		}
	}
	return false
}

func dartProjectable(op, layer string) bool {
	switch op {
	case "[]":
		return layer == "List" || layer == "Map"
	case "*":
		return layer == "List" || layer == "Set" || layer == "Iterable"
	case "~":
		return layer == "Future" || layer == "FutureOr"
	case "()":
		return layer == "()"
	}
	return false
}

func (q *dartLookup) projected(f *file, p dartProjection, ops string) dartNode {
	for layer := range strings.SplitSeq(p.layers, ".") {
		op, tail, _ := strings.Cut(ops, ".")
		if !dartProjectable(op, layer) {
			return dartNode{}
		}
		// A workspace declaration can shadow an implicit core type, including
		// after an edit to an imported module.
		if layer != "()" && q.visible(f, "", layer).file != nil {
			return dartNode{}
		}
		ops = tail
	}
	if ops != "" {
		return dartNode{}
	}
	return q.resolve(f, p.elem)
}

func dartProjectionStep(step string) bool {
	return step == "~" || step == "[]" || step == "*"
}

// Combine adjacent operations before attempting to resolve the element type.
func dartProjectionSteps(first, rest string) (string, string) {
	for len(first) < 32 && rest != "" {
		next, tail, _ := strings.Cut(rest, ".")
		if !dartProjectionStep(next) {
			break
		}
		if first != "" {
			first += "."
		}
		first, rest = first+next, tail
	}
	return first, rest
}

func dartProjectionSource(source binding, steps string) (binding, string) {
	// Inferred locals can hold a partially unwrapped value. Keep its source
	// and carry its operations forward to the actual container declaration.
	for source.module == dartName && len(steps) < 32 {
		at := strings.LastIndexByte(source.name, '.')
		if at < 0 || !dartProjectionStep(source.name[at+1:]) {
			break
		}
		steps = source.name[at+1:] + "." + steps
		source.name = source.name[:at]
	}
	return source, steps
}

func (q *dartLookup) project(n dartNode, ops string) dartNode {
	for n.file != nil && q.steps > 0 {
		if p, ok := n.file.dart.projections[n.span]; ok {
			return q.projected(n.file, p, ops)
		}
		if !dartValue(n) {
			break
		}
		source, all := dartProjectionSource(n.decl().typ, ops)
		parent := q.resolve(n.file, source)
		if strings.HasSuffix(source.name, "()") && dartValue(parent) {
			return q.callWith(parent, all)
		}
		n, ops = parent, all
	}
	return dartNode{}
}
