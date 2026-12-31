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
	paths  []binding
	record bool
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
		p.elem, p.paths, p.record = inner.elem, inner.paths, inner.record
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
		if last.Kind() == "record_type" {
			p.paths = d.recordFields(last)
			p.record = true
			return p, len(p.paths) > 0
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

func dartIterable(layer string) bool {
	return layer == "List" || layer == "Set" || layer == "Iterable"
}

// Return the unconsumed suffix only after reaching a single element.
// Selecting Map.values or Iterable.where by itself still denotes a collection.
func dartConsumeLayer(layer, ops string) (string, bool) {
	for ops != "" {
		op, tail, _ := strings.Cut(ops, ".")
		switch op {
		case "[]":
			return tail, layer == "List" || layer == "Map"
		case "values":
			if layer != "Map" {
				return "", false
			}
			layer = "Iterable"
		case "~":
			return tail, layer == "Future" || layer == "FutureOr"
		case "()":
			return tail, layer == "()"
		default:
			if !dartIterable(layer) {
				return "", false
			}
			switch op {
			case "where()":
				layer = "Iterable"
			case "toList()":
				layer = "List"
			case "toSet()":
				layer = "Set"
			case "*", "first", "last", "single", "firstWhere()", "singleWhere()", "lastWhere()", "elementAt()":
				return tail, true
			default:
				return "", false
			}
		}
		ops = tail
	}
	return "", false
}

func dartSequenceStep(step string) bool {
	switch step {
	case "values", "where()", "toList()", "toSet()", "first", "last", "single", "firstWhere()", "singleWhere()", "lastWhere()", "elementAt()":
		return true
	}
	return false
}

func (q *dartLookup) projected(f *file, p dartProjection, ops string) dartNode {
	for layer := range strings.SplitSeq(p.layers, ".") {
		tail, ok := dartConsumeLayer(layer, ops)
		if !ok {
			return dartNode{}
		}
		// A workspace declaration can shadow an implicit core type, including
		// after an edit to an imported module.
		if layer != "()" && q.visible(f, "", layer).file != nil {
			return dartNode{}
		}
		ops = tail
	}
	return q.projectionValue(f, p, ops)
}

func dartProjectionStep(step string) bool {
	return step == "~" || step == "[]" || step == "*" || strings.HasPrefix(step, "#")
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

func dartProjectionSource(source binding, steps string, sequence bool) (binding, string) {
	// Inferred locals can hold a partially unwrapped value. Keep its source
	// and carry its operations forward to the actual container declaration.
	for source.module == dartName && len(steps) < 128 {
		at := strings.LastIndexByte(source.name, '.')
		if at < 0 || !(dartProjectionStep(source.name[at+1:]) || sequence && dartSequenceStep(source.name[at+1:])) {
			break
		}
		if steps != "" {
			steps = "." + steps
		}
		steps = source.name[at+1:] + steps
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
		source, all := dartProjectionSource(n.decl().typ, ops, false)
		parent := q.resolve(n.file, source)
		if parent.file == nil && q.steps > 0 {
			base, extra := dartProjectionSource(source, all, true)
			if base == source {
				break
			}
			source, all = base, extra
			parent = q.resolve(n.file, source)
		}
		if strings.HasSuffix(source.name, "()") && dartValue(parent) {
			return q.callWith(parent, all)
		}
		n, ops = parent, all
	}
	return dartNode{}
}

// Standard-library selectors are type evidence only. An actual workspace
// getter with the same name takes priority, and a query on the SDK selector
// itself must never return a synthetic location.
func (q *dartLookup) sequence(owner dartNode, step, rest string) (dartNode, string) {
	ops := step
	for len(ops) < 128 && rest != "" {
		head, tail, _ := strings.Cut(rest, ".")
		if dartIterableCallback(head, tail) {
			return q.project(owner, ops+".*"), ""
		}
		if !dartProjectionStep(head) && (tail == "" || !dartSequenceStep(head)) {
			break
		}
		ops, rest = ops+"."+head, tail
	}
	return q.project(owner, ops), rest
}
