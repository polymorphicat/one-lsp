package lexical

import (
	"github.com/polymorphicat/one-lsp/internal/protocol"
	ts "github.com/tree-sitter/go-tree-sitter"
)

// Namespace qualifiers and lexical values occupy separate name spaces. For
// example, a parameter named p cannot shadow the alias in (p/draw p).
type clojureScan struct {
	*builder
	ns         string
	qualifiers scope
}

func (b *builder) scanClojure(root *ts.Node) {
	c := clojureScan{builder: b}
	for i, form := range clojureForms(root) {
		if form.Kind() != "list_lit" {
			c.expr(form, b.top)
			continue
		}
		parts := clojureForms(form)
		if len(parts) == 0 {
			continue
		}
		switch c.head(parts[0], b.top) {
		case "ns":
			if i != 0 || form.HasError() || len(parts) < 2 || clojureID(parts[1]) == nil {
				return
			}
			c.namespace(parts[1:])
		case "in-ns", "require", "refer", "use", "alias", "ns-unalias", "ns-unmap", "load", "load-file":
			// Later forms may be compiled under a different set of mappings.
			return
		default:
			if !form.HasError() {
				c.list(parts, b.top, true)
			}
		}
	}
}

// Discarded forms and comments do not consume a position in a parameter
// vector, a let pair, or a require option. Metadata belongs to the next form.
func clojureForms(n *ts.Node) []*ts.Node {
	count := n.NamedChildCount()
	forms := make([]*ts.Node, 0, count)
	for i := uint(0); i < count; i++ {
		child := n.NamedChild(i)
		switch child.Kind() {
		case "comment", "dis_expr", "meta_lit", "old_meta_lit":
			continue
		}
		forms = append(forms, child)
	}
	return forms
}

func clojureID(n *ts.Node) *ts.Node {
	if n.Kind() != "sym_lit" || n.ChildByFieldName("namespace") != nil {
		return nil
	}
	return n.ChildByFieldName("name")
}

func (c *clojureScan) head(n *ts.Node, s *scope) string {
	if n.Kind() != "sym_lit" {
		return ""
	}
	name := c.text(n.ChildByFieldName("name"))
	if ns := n.ChildByFieldName("namespace"); ns != nil {
		if c.text(ns) == "clojure.core" {
			return name
		}
		return ""
	}
	if _, shadowed := s.lookup(name); shadowed {
		return ""
	}
	return name
}

func (c *clojureScan) expr(n *ts.Node, s *scope) {
	if n.HasError() {
		return
	}
	switch n.Kind() {
	case "sym_lit":
		c.symbol(n, s)
	case "list_lit", "anon_fn_lit":
		c.list(clojureForms(n), s, false)
	case "vec_lit", "map_lit", "set_lit", "derefing_lit":
		c.body(clojureForms(n), s)
	}
	// Quoted data, reader conditionals, tagged literals and reader eval
	// are not evidence that their symbols name active lexical bindings.
}

func (c *clojureScan) body(forms []*ts.Node, s *scope) {
	for _, n := range forms {
		c.expr(n, s)
	}
}

func (c *clojureScan) list(parts []*ts.Node, s *scope, top bool) {
	if len(parts) == 0 {
		return
	}
	args := parts[1:]
	if top && c.testMacro(parts[0], s) {
		c.symbol(parts[0], s)
		c.declare("deftest", args)
		return
	}
	switch head := c.head(parts[0], s); head {
	case "defn", "defn-", "def", "defonce":
		if top {
			c.declare(head, args)
		}
	case "fn", "fn*":
		if len(args) > 0 && clojureID(args[0]) != nil {
			s = &scope{parent: s}
			c.define(clojureID(args[0]), s, 12, "")
			args = args[1:]
		}
		for _, arm := range clojureArities(args) {
			c.arity(arm, s)
		}
	case "let", "let*", "loop", "loop*", "with-open":
		c.let(args, s)
	case "if-let", "if-some", "when-let", "when-some", "when-first":
		c.branch(head, args, s)
	case "quote", "var", "comment", "ns", "in-ns", "require", "refer", "use", "alias", "declare",
		"letfn", "binding", "with-redefs", "for", "doseq", "dotimes", "as->", "catch", "case", "reify", "proxy",
		"defmacro", "defmethod", "defmulti", "defrecord", "deftype", "defprotocol", "extend-type", "extend-protocol":
		// These forms introduce bindings or data positions we cannot infer
		// by treating every argument as a value in the enclosing scope.
		return
	default:
		c.body(parts, s)
	}
}

// Recognize the standard test macro only through a verified namespace
// binding. An unqualified user function named deftest can take data.
func (c *clojureScan) testMacro(n *ts.Node, s *scope) bool {
	if n.Kind() != "sym_lit" || c.text(n.ChildByFieldName("name")) != "deftest" {
		return false
	}
	if ns := n.ChildByFieldName("namespace"); ns != nil {
		b, ok := c.qualifiers.lookup(c.text(ns))
		return ok && b.module != ambiguous && b.name == "clojure.test"
	}
	b, ok := s.lookup("deftest")
	return ok && b.module == qualified && b.name == "clojure.test/deftest"
}

func (c *clojureScan) declare(head string, args []*ts.Node) {
	if len(args) < 2 {
		return
	}
	id := clojureID(args[0])
	if id == nil {
		return
	}
	name := c.text(id)
	private := head == "defn-" || c.private(args[0])
	body := args[1:]
	kind := 13
	var arms [][]*ts.Node
	if head == "deftest" {
		kind = 12
	} else if head == "defn" || head == "defn-" {
		kind = 12
		if body[0].Kind() == "str_lit" {
			body = body[1:]
		}
		if len(body) > 0 && body[0].Kind() == "map_lit" {
			private = private || c.private(body[0])
			body = body[1:]
		}
		if len(body) > 1 && body[0].Kind() == "list_lit" && body[len(body)-1].Kind() == "map_lit" {
			private = private || c.private(body[len(body)-1])
			body = body[:len(body)-1]
		}
		arms = clojureArities(body)
		if len(arms) == 0 {
			return
		}
	} else if len(body) != 1 && !(len(body) == 2 && body[0].Kind() == "str_lit") {
		return
	}

	key, export := c.ns+"/"+name, ""
	if c.ns != "" && !private {
		export = key
	}
	_, duplicate := c.top.lookup(name)
	c.define(id, c.top, kind, export)
	if duplicate {
		c.top.put(name, binding{module: ambiguous})
		if _, ok := c.exports[key]; ok {
			c.exports[key] = binding{module: ambiguous}
		}
	}
	if head == "deftest" {
		c.body(body, c.top)
	} else if kind == 12 {
		for _, arm := range arms {
			c.arity(arm, c.top)
		}
	} else {
		c.expr(body[len(body)-1], c.top)
	}
}

func (c *clojureScan) private(n *ts.Node) bool {
	if n.Kind() == "map_lit" {
		for i, entry := range clojureForms(n) {
			if i%2 == 0 && c.text(entry) == ":private" {
				return true
			}
		}
		return false
	}
	for i, count := uint(0), n.NamedChildCount(); i < count; i++ {
		meta := n.NamedChild(i)
		if meta.Kind() != "meta_lit" && meta.Kind() != "old_meta_lit" {
			continue
		}
		if v := meta.ChildByFieldName("value"); v != nil && (c.text(v) == ":private" || v.Kind() == "map_lit" && c.private(v)) {
			return true
		}
	}
	return false
}

// A list headed by defn is insufficient evidence for an implementation
// while a user is still typing the signature or an arity clause.
func clojureArities(forms []*ts.Node) [][]*ts.Node {
	if len(forms) == 0 {
		return nil
	}
	if len(forms) > 1 && forms[0].Kind() == "vec_lit" {
		return [][]*ts.Node{forms}
	}
	arms := make([][]*ts.Node, 0, len(forms))
	for _, clause := range forms {
		if clause.Kind() != "list_lit" {
			return nil
		}
		arm := clojureForms(clause)
		if len(arm) < 2 || arm[0].Kind() != "vec_lit" {
			return nil
		}
		arms = append(arms, arm)
	}
	return arms
}

func (c *clojureScan) arity(parts []*ts.Node, s *scope) {
	local := &scope{parent: s}
	params := clojureForms(parts[0])
	for i, param := range params {
		id := clojureID(param)
		if id == nil {
			return // An unsupported binding pattern must not leak an outer name.
		}
		name := c.text(id)
		if name == "&" {
			if i != len(params)-2 {
				return
			}
			continue
		}
		if _, duplicate := local.names[name]; duplicate && name != "_" {
			return
		}
		c.define(id, local, 13, "")
	}
	c.body(parts[1:], local)
}

func (c *clojureScan) branch(head string, args []*ts.Node, s *scope) {
	if len(args) < 2 || args[0].Kind() != "vec_lit" {
		return
	}
	pair := clojureForms(args[0])
	if len(pair) != 2 || clojureID(pair[0]) == nil {
		return
	}
	c.expr(pair[1], s)
	inner := &scope{parent: s}
	c.define(clojureID(pair[0]), inner, 13, "")
	if head == "if-let" || head == "if-some" {
		c.expr(args[1], inner)
		if len(args) == 3 {
			c.expr(args[2], s)
		}
		return
	}
	c.body(args[1:], inner)
}

func (c *clojureScan) let(args []*ts.Node, s *scope) {
	if len(args) < 2 || args[0].Kind() != "vec_lit" {
		return
	}
	pairs := clojureForms(args[0])
	if len(pairs)%2 != 0 {
		return
	}
	for i := 0; i < len(pairs); i += 2 {
		id := clojureID(pairs[i])
		if id == nil {
			return
		}
		// A binding becomes visible only after its initializer. Preserve
		// that scope for delayed use resolution, even for repeated names.
		c.expr(pairs[i+1], s)
		s = &scope{parent: s}
		c.define(id, s, 13, "")
	}
	c.body(args[1:], s)
}

// ClojureImplementation accepts only a uniquely bound defn or defn- form.
// A parameter, a plain def and a namespace all have definitions but no
// statically known function body.
func (idx *Index) ClojureImplementation(uri string, at protocol.Position) []protocol.Location {
	defs := idx.Definition(uri, at)
	if len(defs) != 1 {
		return nil
	}
	f := idx.files[protocol.FilePath(defs[0].URI)]
	if f == nil || f.lang != "clojure" {
		return nil
	}
	for _, sym := range f.outline {
		if sym.span == defs[0].Range && sym.kind == 12 {
			return defs
		}
	}
	return nil
}
