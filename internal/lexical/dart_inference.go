package lexical

import (
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	ts "github.com/tree-sitter/go-tree-sitter"
)

// A single covariant input can determine an otherwise unknown return type.
// Keep the rule with the function and the evidence with its caller. Neither
// stores a declaration from another file or a previous buffer version.
type dartRule struct {
	source, guard   int
	future, closure bool
}
type dartEvidence struct {
	kind int
	path binding
}

const (
	dartIterableInput = iota + 1
	dartThunkResult
	dartCallbackParam
)

// Only a bare type parameter and Future<T> are implemented here. Reject
// bounds and additional sources of inference instead of guessing a join.
func (d *dartScanner) resultRule(sig, id *ts.Node, nested *scope) {
	types := dartChild(sig, "type_parameters")
	args := dartChild(sig, "formal_parameter_list")
	if types == nil || args == nil || sig.HasError() {
		return
	}
	typ := strings.TrimSuffix(d.typePath(sig, id), "?")
	r := dartRule{source: -1, guard: -1}
	if inner := dartChild(sig, "type_arguments"); inner != nil {
		if typ != "Future" {
			return
		}
		arg := dartElementArg(inner, 1)
		if arg == nil || arg.Kind() != "type_identifier" || dartQualified(arg) {
			return
		}
		typ, r.future = d.text(arg), true
	}
	found := false
	for i := uint(0); i < types.NamedChildCount(); i++ {
		t := types.NamedChild(i)
		if t.Kind() == "type_parameter" && d.text(dartChild(t, "type_identifier")) == typ {
			// An unrelated top-level class named T cannot supply members of T.
			d.types[d.span(id)] = nested
			found = t.NamedChildCount() == 1
			break
		}
	}
	if !found {
		return
	}
	pos := 0
	for i := uint(0); i < args.NamedChildCount(); i++ {
		arg := args.NamedChild(i)
		if arg.IsExtra() {
			continue
		}
		if d.usesType(arg, typ, 0) {
			if arg.Kind() != "formal_parameter" || !d.matchInput(arg, typ, pos, &r) {
				return
			}
		}
		pos++
	}
	if r.source < 0 {
		return
	}
	if d.dart.rules == nil {
		d.dart.rules = make(map[protocol.Range]dartRule)
	}
	d.dart.rules[d.span(id)] = r
}

func (d *dartScanner) usesType(n *ts.Node, name string, depth int) bool {
	if depth > 12 {
		return true
	}
	if n.Kind() == "type_identifier" && d.text(n) == name {
		return true
	}
	for i := uint(0); i < n.NamedChildCount(); i++ {
		if d.usesType(n.NamedChild(i), name, depth+1) {
			return true
		}
	}
	return false
}

func (d *dartScanner) matchInput(arg *ts.Node, typ string, position int, r *dartRule) bool {
	if fn := dartChild(arg, "function_type"); fn != nil {
		in := dartChild(fn, "parameter_type_list")
		if in == nil || dartChild(fn, "type_parameters") != nil {
			return false
		}
		if in.NamedChildCount() == 0 && d.typePath(fn, in) == typ && dartChild(fn, "type_arguments") == nil && r.source < 0 {
			r.source, r.closure = position, true
			return true
		}
		if in.NamedChildCount() != 1 || r.guard >= 0 {
			return false
		}
		param := dartChild(in, "normal_parameter_type")
		if param == nil || d.typePath(param, nil) != typ || dartChild(param, "type_arguments") != nil {
			return false
		}
		for i := uint(0); i < fn.NamedChildCount(); i++ {
			part := fn.NamedChild(i)
			if part.Id() != in.Id() && d.usesType(part, typ, 0) {
				return false
			}
		}
		r.guard = position
		return true
	}
	last := dartElementArg(dartChild(arg, "type_arguments"), 1)
	if r.source >= 0 || d.typePath(arg, nil) != "Iterable" || last == nil || last.Kind() != "type_identifier" || dartQualified(last) || d.text(last) != typ {
		return false
	}
	r.source = position
	return true
}

// Capture argument paths only for inferred initializers with a closure.
// Reject explicit type arguments, chained calls on the result and recovered
// syntax. An ordinary call stays on the normal declared-result path.
func (d *dartScanner) callEvidence(id, value *ts.Node, typ string) {
	if !strings.HasSuffix(strings.TrimSuffix(typ, ".~"), "()") || value == nil || value.HasError() {
		return
	}
	if value.Kind() == "unary_expression" {
		value = value.NamedChild(0)
	}
	if value != nil && value.Kind() == "await_expression" {
		value = value.NamedChild(0)
	}
	if value == nil || value.Kind() != "identifier" {
		return
	}
	last := value
	for next := dartNext(last); next != nil; next = dartNext(last) {
		if next.Kind() != "selector" || dartArguments(last) != nil {
			return
		}
		last = next
	}
	args := dartArguments(last)
	if args == nil || args.HasError() || args.NamedChildCount() > 16 || dartChild(dartChild(last, "argument_part"), "type_arguments") != nil {
		return
	}
	hasFunc := false
	for i := uint(0); i < args.NamedChildCount(); i++ {
		if dartChild(args.NamedChild(i), "function_expression") != nil {
			hasFunc = true
			break
		}
	}
	if !hasFunc {
		return
	}
	var inputs []dartEvidence
	for i := uint(0); i < args.NamedChildCount(); i++ {
		arg := args.NamedChild(i)
		if arg.IsExtra() {
			continue
		}
		if arg.Kind() != "argument" {
			break
		}
		inputs = append(inputs, d.evidence(arg.NamedChild(0)))
	}
	if len(inputs) == 0 {
		return
	}
	if d.dart.arguments == nil {
		d.dart.arguments = make(map[protocol.Range][]dartEvidence)
	}
	d.dart.arguments[d.span(id)] = inputs
}

func (d *dartScanner) evidence(v *ts.Node) dartEvidence {
	if v == nil {
		return dartEvidence{}
	}
	if v.Kind() != "function_expression" {
		if v.Kind() == "identifier" {
			return dartEvidence{kind: dartIterableInput, path: binding{name: d.infer(v)}}
		}
		return dartEvidence{}
	}
	args := v.ChildByFieldName("parameters")
	body := v.ChildByFieldName("body")
	if args == nil || body == nil || dartNext(v) != nil || dartChild(v, "type_parameters") != nil {
		return dartEvidence{}
	}
	if args.NamedChildCount() == 1 {
		if a := dartChild(args, "formal_parameter"); a != nil {
			return dartEvidence{kind: dartCallbackParam, path: binding{name: d.typePath(a, a.ChildByFieldName("name"))}}
		}
	}
	if args.NamedChildCount() != 0 || body.ChildCount() == 0 || body.Child(0).Kind() == "async" || body.Child(0).Kind() == "sync" {
		return dartEvidence{}
	}
	expr := body.NamedChild(0)
	if expr != nil && expr.Kind() == "block" {
		if expr.NamedChildCount() != 1 || expr.NamedChild(0).Kind() != "return_statement" {
			return dartEvidence{}
		}
		expr = expr.NamedChild(0).NamedChild(0)
	}
	if expr == nil || expr.Kind() != "identifier" {
		return dartEvidence{}
	}
	return dartEvidence{kind: dartThunkResult, path: binding{name: d.infer(expr)}}
}

func (q *dartLookup) genericResult(n dartNode, inputs []dartEvidence) (dartNode, bool) {
	target := n.decl().typ
	var awaited bool
	target.name, awaited = strings.CutSuffix(target.name, ".~")
	callee := q.resolve(n.file, target)
	if callee.file == nil {
		return dartNode{}, false
	}
	r, ok := callee.file.dart.rules[callee.span]
	if !ok {
		return dartNode{}, false
	}
	if r.source < 0 || r.source >= len(inputs) || r.guard >= len(inputs) || r.future != awaited {
		return dartNode{}, true
	}
	if r.future && q.shadowedCore(callee.file, "Future") || !r.closure && q.shadowedCore(callee.file, "Iterable") {
		return dartNode{}, true
	}
	input := inputs[r.source]
	value := q.resolve(n.file, input.path)
	switch {
	case r.closure && input.kind == dartThunkResult:
		if strings.HasSuffix(input.path.name, "()") {
			if dartValue(value) {
				value = q.callWith(value, "")
			}
		} else if !dartValue(value) && value.decl().kind != dartEnumMember {
			// Returning a class literal or a method tear-off does not invoke it.
			return dartNode{}, true
		}
	case !r.closure && input.kind == dartIterableInput:
		value = q.project(value, "*")
	default:
		return dartNode{}, true
	}
	result := q.class(value)
	if r.guard >= 0 {
		guard := inputs[r.guard]
		if guard.kind != dartCallbackParam || q.resolve(n.file, guard.path) != result {
			return dartNode{}, true
		}
	}
	return result, true
}

func (q *dartLookup) shadowedCore(f *file, name string) bool {
	_, local := f.exports[name]
	return local || q.visible(f, "", name).file != nil
}
