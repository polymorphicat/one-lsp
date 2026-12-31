package lexical

import (
	ts "github.com/tree-sitter/go-tree-sitter"
	"strconv"
	"strings"
)

// Callback slots are resolved from the current callee. A callback type
// imported by the callee need not be in scope at the call site.
const dartCallback = "^"

func (d *dartScanner) bindCallback(fn *ts.Node, path string, slot int) {
	if d.callbacks == nil {
		d.callbacks = make(map[uintptr]string)
	}
	d.callbacks[fn.Id()] = path + "." + dartCallback + strconv.Itoa(slot)
}

func (d *dartScanner) callbackInput(fn, id *ts.Node, s *scope) {
	args := dartChild(fn, "parameter_type_list")
	if fn.HasError() || dartChild(fn, "type_parameters") != nil || args == nil || args.NamedChildCount() != 1 {
		return
	}
	arg := dartChild(args, "normal_parameter_type")
	if arg == nil {
		return
	}
	if typed := dartChild(arg, "typed_identifier"); typed != nil {
		arg = typed
	}
	if t := d.typePath(arg, nil); t != "" && t != "dynamic" {
		d.setProjection(id, s, dartProjection{layers: dartCallback, elem: binding{name: t}})
	}
}

func (q *dartLookup) inputOf(callee dartNode, slot string) dartNode {
	i, err := strconv.Atoi(strings.TrimPrefix(slot, dartCallback))
	params := callee.decl().params
	if err != nil || i < 0 || i >= len(params) || params[i].named {
		return dartNode{}
	}
	p := callee.file.dart.projections[params[i].span]
	if p.layers != dartCallback {
		return dartNode{}
	}
	return q.resolve(callee.file, p.elem)
}

func dartIterableCallback(step, rest string) bool {
	if rest != dartCallback+"0" {
		return false
	}
	switch step {
	case "map()", "where()", "any()", "every()", "firstWhere()", "lastWhere()", "singleWhere()", "forEach()", "takeWhile()", "skipWhile()", "expand()":
		return true
	}
	return false
}
