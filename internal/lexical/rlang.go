package lexical

import (
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	ts "github.com/tree-sitter/go-tree-sitter"
)

// R evaluates an ordinary assignment's initializer against the old environment.
// Function bodies, in contrast, can call themselves and later helpers. Keep
// these environments only for this walk. The index stores resolved spans.
type rScan struct {
	*builder
	outer      *scope // enclosing environment of the current function
	source     protocol.Range
	changedDir bool
	late       []rCapture
}

type rCapture struct {
	span    protocol.Range
	outer   *scope
	key     string
	initial binding
}

// In call position a scalar is not evidence of a function. Retain the plain
// export as well so a function passed as a value has the same declaration.
const rCallPrefix = "\x00r:call:"

func (b *builder) scanR(root *ts.Node) {
	r := rScan{builder: b}
	r.walk(root, b.top)
	for _, u := range r.late {
		r.bindRead(u)
	}
}

func (r *rScan) identifier(n *ts.Node) string {
	if n == nil || n.Kind() != "identifier" || n.IsMissing() {
		return ""
	}
	name := r.text(n)
	if strings.HasPrefix(name, "`") {
		if len(name) < 3 || !strings.HasSuffix(name, "`") || strings.Contains(name, "\\") {
			return ""
		}
		return name[1 : len(name)-1]
	}
	return name
}

func (r *rScan) declare(n *ts.Node, s *scope, function, parameter bool) {
	name := r.identifier(n)
	if name == "" {
		return
	}
	kind, export := 13, ""
	if function {
		kind = 12
	}
	if s == r.top {
		// Replacing a function changes subsequent calls only.
		export = name
		delete(r.exports, name)
		delete(r.exports, rCallPrefix+name)
	}
	r.defineKey(n, s, kind, name, export)
	t := s.names[name]
	if function || parameter {
		s.put(rCallPrefix+name, t)
		if s == r.top {
			r.exports[rCallPrefix+name] = t
		}
	} else {
		// Never fall through a local value to a homonymous imported function.
		s.put(rCallPrefix+name, binding{module: ambiguous})
	}
}

func (r *rScan) read(n *ts.Node, s *scope, call bool) {
	name := r.identifier(n)
	if name == "" {
		return
	}
	span := r.span(n)
	key := name
	if call {
		key = rCallPrefix + name
	}
	if r.completionAt(n) {
		// A source() may replace an earlier global. Never offer an old
		// spelling without a current local declaration to support it.
		visible := visibleNames(s)
		if r.source != (protocol.Range{}) {
			for candidate := range visible.names {
				if r.target(s, candidate).module == included {
					delete(visible.names, candidate)
				}
			}
		}
		r.uses = append(r.uses, use{span: span, scope: visible, name: key})
	}
	// A later assignment in this function cannot affect an earlier read.
	for ; s != r.top && s != r.outer; s = s.parent {
		if t, ok := s.names[key]; ok {
			if t.module == "" {
				r.reference(n, t)
			}
			return
		}
	}
	u := rCapture{span: span, outer: s, key: key}
	if r.outer != nil {
		u.initial = r.target(s, key)
		r.late = append(r.late, u)
		return
	}
	r.bindRead(u)
}

func (r *rScan) target(s *scope, key string) binding {
	for ; s != r.top; s = s.parent {
		if t, ok := s.names[key]; ok {
			return t
		}
	}
	// A source can replace a top-level declaration, never a local or formal.
	if r.source != (protocol.Range{}) {
		global, ok := s.names[strings.TrimPrefix(key, rCallPrefix)]
		if !ok || global.module == "" && protocol.Compare(global.span.Start, r.source.Start) < 0 {
			return binding{module: included, name: key, span: r.source}
		}
	}
	return s.names[key]
}

func (r *rScan) bindRead(u rCapture) {
	t := r.target(u.outer, u.key)
	// A closure can run on either side of a replacement. Allow forward
	// references, but do not choose between different visible bindings.
	if t == (binding{}) || t.module == ambiguous || u.initial != (binding{}) && u.initial != t {
		return
	}
	r.refs = append(r.refs, ref{u.span, t})
}

func (r *rScan) function(n *ts.Node, s *scope) {
	body := &scope{parent: s}
	previous := r.outer
	r.outer = s
	// A lazy default can refer to any formal, including a later one.
	if params := n.ChildByFieldName("parameters"); params != nil {
		for i, count := uint(0), params.NamedChildCount(); i < count; i++ {
			if param := params.NamedChild(i); param.Kind() == "parameter" {
				r.declare(param.ChildByFieldName("name"), body, false, true)
			}
		}
		for i, count := uint(0), params.NamedChildCount(); i < count; i++ {
			if param := params.NamedChild(i); param.Kind() == "parameter" {
				r.walk(param.ChildByFieldName("default"), body)
			}
		}
	}
	r.walk(n.ChildByFieldName("body"), body)
	r.outer = previous
}

func (r *rScan) binary(n *ts.Node, s *scope) {
	left, right := n.ChildByFieldName("lhs"), n.ChildByFieldName("rhs")
	switch r.text(n.ChildByFieldName("operator")) {
	case "->":
		left, right = right, left
	case "<-", "=":
	case "<<-":
		r.walk(right, s)
		return
	case "->>":
		r.walk(left, s)
		return
	case "?", "~", ":=": // help, formulas and data masking
		return
	case "&&", "||":
		r.walk(left, s)
		r.branches(s, nil, right)
		return
	default:
		r.walk(left, s)
		r.walk(right, s)
		return
	}
	if right == nil || right.IsMissing() || r.identifier(left) == "" {
		// A replacement such as x$col <- value does not declare col.
		r.walk(right, s)
		return
	}
	if right.Kind() == "function_definition" {
		r.declare(left, s, true, false)
		r.function(right, s)
	} else {
		r.walk(right, s)
		r.declare(left, s, false, false)
	}
}

// Braces do not introduce environments. Isolate only paths which might
// never execute, then mask any uncertain writes outside that path.
func (r *rScan) branches(s *scope, variable *ts.Node, paths ...*ts.Node) {
	var changed []string
	for _, path := range paths {
		if path == nil {
			continue
		}
		branch := &scope{parent: s}
		r.declare(variable, branch, false, false)
		r.walk(path, branch)
		for name := range branch.names {
			changed = append(changed, name)
		}
	}
	for _, name := range changed {
		s.put(name, binding{module: ambiguous})
		if s == r.top {
			r.exports[name] = binding{module: ambiguous}
		}
	}
}

func (r *rScan) walk(n *ts.Node, s *scope) {
	if n == nil || n.IsMissing() || n.IsError() {
		return
	}
	switch n.Kind() {
	case "identifier":
		r.read(n, s, false)
	case "function_definition":
		r.function(n, s)
	case "binary_operator":
		r.binary(n, s)
	case "call":
		r.call(n, s)
	case "argument":
		// A named actual is a label, not an assignment or a variable read.
		r.walk(n.ChildByFieldName("value"), s)
	case "extract_operator":
		r.walk(n.ChildByFieldName("lhs"), s)
	case "namespace_operator", "string", "comment":
		return
	case "unary_operator":
		switch r.text(n.ChildByFieldName("operator")) {
		case "?", "~":
			return
		}
		r.walk(n.ChildByFieldName("rhs"), s)
	case "if_statement":
		r.walk(n.ChildByFieldName("condition"), s)
		r.branches(s, nil, n.ChildByFieldName("consequence"), n.ChildByFieldName("alternative"))
	case "for_statement":
		r.walk(n.ChildByFieldName("sequence"), s)
		r.branches(s, n.ChildByFieldName("variable"), n.ChildByFieldName("body"))
	case "while_statement", "repeat_statement":
		r.walk(n.ChildByFieldName("condition"), s)
		r.branches(s, nil, n.ChildByFieldName("body"))
	default:
		for i, count := uint(0), n.NamedChildCount(); i < count; i++ {
			r.walk(n.NamedChild(i), s)
		}
	}
}
