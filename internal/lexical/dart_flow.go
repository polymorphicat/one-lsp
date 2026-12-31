package lexical

import (
	"strconv"
	"strings"

	ts "github.com/tree-sitter/go-tree-sitter"
)

// A choice keeps the provenance of each value rather than a class name
// copied from the first arm. Re-resolve the paths after dependency changes.
func (d *dartScanner) inferProjection(id, value *ts.Node, s *scope, loop bool) {
	if value == nil || value.HasError() {
		return
	}
	var p dartProjection
	switch value.Kind() {
	case "conditional_expression", "if_null_expression":
		if dartNext(value) != nil {
			return
		}
		left, right := "consequence", "alternative"
		if value.Kind() == "if_null_expression" {
			left, right = "first", "second"
		}
		for _, key := range []string{left, right} {
			path := d.branchValue(value.ChildByFieldName(key), loop)
			if path == "" {
				return
			}
			p.paths = append(p.paths, binding{name: path})
		}
	case "list_literal", "set_or_map_literal":
		var ok bool
		p, ok = d.literalProjection(value)
		if !ok {
			return
		}
		if loop {
			if !dartIterable(p.layers) || p.record {
				return
			}
			p.layers = ""
		}
	default:
		return
	}
	d.setProjection(id, s, p)
}

func (d *dartScanner) branchValue(v *ts.Node, loop bool) string {
	path := d.infer(v)
	if !loop || v == nil {
		return path
	}
	if path != "" {
		return path + ".*"
	}
	// A typed literal contributes its element type to a for-in loop.
	if v.Kind() == "list_literal" || v.Kind() == "set_or_map_literal" {
		typ := "List"
		if v.Kind() == "set_or_map_literal" {
			typ = "Set"
		}
		if p, ok := d.genericLayers(typ, dartChild(v, "type_arguments")); ok && p.layers == typ && !p.record {
			return p.elem.name
		}
	}
	return ""
}

func (d *dartScanner) literalProjection(value *ts.Node) (dartProjection, bool) {
	typ := "List"
	args := dartChild(value, "type_arguments")
	if value.Kind() == "set_or_map_literal" {
		typ = "Set"
		if dartElementArg(args, 2) != nil {
			typ = "Map"
		}
	}
	if args != nil {
		if dartNext(value) != nil {
			return dartProjection{}, false
		}
		return d.genericLayers(typ, args)
	}
	if typ != "List" || value.NamedChildCount() > 12 {
		return dartProjection{}, false
	}
	// A list of spreads has the common element type of its inputs. where
	// preserves elements, unlike map, expand or an arbitrary callback.
	p := dartProjection{layers: typ}
	if next := dartNext(value); next != nil {
		selector := dartChild(dartSelector(next), "identifier")
		args := dartNext(next)
		if d.text(selector) != "where" || dartArguments(args) == nil || dartNext(args) != nil {
			return dartProjection{}, false
		}
		p.layers = "Iterable"
	}
	for i := uint(0); i < value.NamedChildCount(); i++ {
		part := value.NamedChild(i)
		if part.IsExtra() {
			continue
		}
		if part.Kind() != "spread_element" {
			return dartProjection{}, false
		}
		path := d.infer(part.NamedChild(0))
		if path == "" {
			return dartProjection{}, false
		}
		p.paths = append(p.paths, binding{name: path + ".*"})
	}
	return p, len(p.paths) > 0
}

// Only plain positional records are safe to match by ordinal. Named fields,
// mixed patterns and type arguments inside a slot need different rules.
func (d *dartScanner) recordFields(typ *ts.Node) []binding {
	count := typ.NamedChildCount()
	if count == 0 || count > 12 {
		return nil
	}
	fields := make([]binding, 0, count)
	for i := uint(0); i < count; i++ {
		field := typ.NamedChild(i)
		if field.Kind() != "record_type_field" || dartChild(field, "type_arguments") != nil {
			return nil
		}
		name := d.typePath(field, nil)
		if name == "" {
			return nil
		}
		fields = append(fields, binding{name: name})
	}
	return fields
}

func dartSlot(arity, index uint) string {
	return "#" + strconv.Itoa(int(arity)) + ":" + strconv.Itoa(int(index))
}

func (d *dartScanner) destructure(loop *ts.Node, s *scope) bool {
	pattern := dartChild(loop, "record_pattern")
	if pattern == nil || pattern.NamedChildCount() == 0 || pattern.NamedChildCount() > 12 {
		return false
	}
	var names []*ts.Node
	for i := uint(0); i < pattern.NamedChildCount(); i++ {
		item := pattern.NamedChild(i)
		if item.Kind() != "constant_pattern" || item.NamedChildCount() != 1 || item.NamedChild(0).Kind() != "identifier" {
			return false
		}
		names = append(names, item.NamedChild(0))
	}
	// Resolve the iterable outside the pattern scope.
	value := loop.ChildByFieldName("value")
	path := d.infer(value)
	d.children(loop, s.parent, pattern)
	for i, name := range names {
		if d.text(name) == "_" {
			continue
		}
		d.record(name, s, dartDecl{kind: dartVariable})
		if path != "" {
			decl := d.dart.decls[d.span(name)]
			decl.typ = dartBind(s.parent, path+".*."+dartSlot(uint(len(names)), uint(i)))
			d.dart.decls[d.span(name)] = decl
		}
	}
	return true
}

func (q *dartLookup) projectionValue(f *file, p dartProjection, ops string) dartNode {
	if p.record {
		for i, source := range p.paths {
			if ops == dartSlot(uint(len(p.paths)), uint(i)) {
				return q.resolve(f, source)
			}
		}
		return dartNode{}
	}
	if ops != "" {
		return dartNode{}
	}
	if len(p.paths) == 0 {
		return q.resolve(f, p.elem)
	}
	var common dartNode
	for _, path := range p.paths {
		v := q.resolve(f, path)
		if strings.HasSuffix(path.name, "()") && dartValue(v) {
			v = q.callWith(v, "")
		}
		result := q.class(v)
		if result.file == nil || common.file != nil && result != common {
			return dartNode{}
		}
		common = result
	}
	return common
}
