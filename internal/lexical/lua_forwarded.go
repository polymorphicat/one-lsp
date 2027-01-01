package lexical

import (
	"github.com/polymorphicat/one-lsp/internal/protocol"
	ts "github.com/tree-sitter/go-tree-sitter"
)

// A snapshot can be tested by a guard. Storing it, writing through it or
// handing it to another consumer loses the proof of a stable receiver.
func (q *luaCapturePass) stableArgument(alias, helper protocol.Range) bool {
	for _, at := range q.uses[alias] {
		n := q.node(at)
		if n == nil {
			return false
		}
		expr := n.Parent()
		if expr != nil && expr.Kind() == "arguments" {
			arg, call := expr.NamedChild(0), expr.Parent()
			if arg == nil || arg.Id() != n.Id() || call == nil {
				return false
			}
			name := call.ChildByFieldName("name")
			if name == nil || q.targets[q.span(name)] != (binding{span: helper}) {
				return false
			}
			continue
		}
		for expr != nil && expr.Kind() == "dot_index_expression" {
			expr = expr.Parent()
		}
		if expr == nil || expr.Kind() != "binary_expression" {
			return false
		}
		op := expr.ChildByFieldName("operator")
		if op == nil {
			return false
		}
		switch q.text(op) {
		case "==", "~=":
		case "and":
			if parent := expr.Parent(); parent == nil || parent.Kind() != "if_statement" {
				return false
			}
		default:
			return false
		}
	}
	return true
}

// Require a single identifier initializer. A computed fallback might
// hand the caller an unrelated object or a different module loader.
func (q *luaCapturePass) directAlias(span protocol.Range) binding {
	name := q.node(span)
	if name == nil {
		return binding{}
	}
	vars := name.Parent()
	if vars == nil || vars.Kind() != "variable_list" || vars.NamedChildCount() != 1 {
		return binding{}
	}
	decl := vars.Parent()
	if decl == nil || decl.Kind() != "assignment_statement" || decl.Parent() == nil || decl.Parent().Kind() != "variable_declaration" {
		return binding{}
	}
	rhs := decl.NamedChild(1)
	if rhs == nil || rhs.Kind() != "expression_list" || rhs.NamedChildCount() != 1 || rhs.NamedChild(0).Kind() != "identifier" {
		return binding{}
	}
	return q.targets[q.span(rhs.NamedChild(0))]
}

func (q *luaCapturePass) globalArgument(call *ts.Node, helper protocol.Range, checked map[protocol.Range]string) string {
	args := call.ChildByFieldName("arguments")
	if args == nil || args.NamedChildCount() == 0 {
		return ""
	}
	arg := args.NamedChild(0)
	if arg.Kind() != "identifier" {
		return ""
	}
	to := q.targets[q.span(arg)]
	alias := to.span
	if to.module == "" {
		if root := checked[alias]; root != "" {
			return root
		}
		if q.reassigned[to.span] || !q.stableArgument(to.span, helper) {
			return ""
		}
		to = q.directAlias(alias)
	}
	if to.module != qualified || to.name == "_G" || !luaMemberName(to.name) {
		return ""
	}
	if _, replaced := q.exports[luaGlobal+to.name]; replaced {
		return ""
	}
	if alias != (protocol.Range{}) {
		checked[alias] = to.name
	}
	return to.name
}

// A private helper can forward its first argument to a member call. Every
// reference to the helper must call it directly with the same global. Reject
// parameter writes, other uses and escapes before committing any references.
func (q *luaCapturePass) bindForwarded(id protocol.Range, uses []protocol.Range) {
	name := q.node(id)
	if name == nil || !luaPrivateFunction(name.Parent()) || q.reassigned[id] {
		return
	}
	fn := name.Parent()
	params := fn.ChildByFieldName("parameters")
	if params == nil || params.NamedChildCount() == 0 || params.NamedChild(0).Kind() != "identifier" {
		return
	}
	param := q.span(params.NamedChild(0))
	if len(q.uses[param]) == 0 || q.reassigned[param] {
		return
	}
	// Several callers can share the same local. Inspect its uses just once.
	checked := make(map[protocol.Range]string)
	root := ""
	for _, at := range uses {
		n := q.node(at)
		if n == nil || !luaCalledDirectly(n) {
			return
		}
		arg := q.globalArgument(n.Parent(), id, checked)
		if arg == "" || root != "" && arg != root {
			return
		}
		root = arg
	}
	var refs []ref
	for _, at := range q.uses[param] {
		n := q.node(at)
		if owner := luaEnclosingFunction(n); owner == nil || owner.Id() != fn.Id() {
			return
		}
		path := root
		var field *ts.Node
		for p := n.Parent(); p != nil && p.Kind() == "dot_index_expression"; p = n.Parent() {
			field = p.ChildByFieldName("field")
			if obj := p.ChildByFieldName("table"); obj == nil || obj.Id() != n.Id() || field == nil || len(path)+len(q.text(field)) >= 1024 {
				return
			}
			path = luaJoin(path, q.text(field))
			if _, replaced := q.exports[luaGlobal+path]; replaced {
				return
			}
			n = p
		}
		if field == nil || !luaCalledDirectly(n) {
			return
		}
		refs = append(refs, ref{span: q.span(field), target: binding{module: qualified, name: path}})
	}
	q.refs = append(q.refs, refs...)
}
