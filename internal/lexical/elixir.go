package lexical

import (
	"iter"
	"strconv"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	ts "github.com/tree-sitter/go-tree-sitter"
)

// Files have no prescribed relationship to module names. The namespace index
// selects a single module first, even if just one of two conflicting modules
// happens to export the requested name and arity.
func (idx *Index) elixirDefinition(f *file, key string) protocol.Location {
	owner, _, member := strings.Cut(key, "\x00")
	loc := idx.lookup(f, owner)
	if !member || loc.URI == "" {
		return loc
	}
	dep := idx.files[protocol.FilePath(loc.URI)]
	if dep == nil {
		return protocol.Location{}
	}
	if target, ok := dep.exports[key]; ok && target.module == "" {
		return protocol.Location{URI: loc.URI, Range: target.span}
	}
	return protocol.Location{}
}

// A caller may use an alias, but its explicit alias directive still spells
// the module's final segment. Also load duplicate modules without this member.
func elixirLookupName(key string) string {
	owner, _, _ := strings.Cut(key, "\x00")
	return owner[strings.LastIndexByte(owner, '.')+1:]
}

// Variables and aliases take effect in source order. Only calls may refer to
// declarations later in the module. Named functions never capture outer locals.
type elixirScanner struct {
	*builder
	owner                    string
	vars, aliases, functions *scope
}

func (b *builder) scanElixir(root *ts.Node) {
	b.spaces = []string{""}
	e := elixirScanner{builder: b, vars: &scope{}, aliases: b.top}
	e.statements(root)
}

func (e elixirScanner) child() elixirScanner {
	e.vars = &scope{parent: e.vars}
	e.aliases = &scope{parent: e.aliases}
	return e
}

func elixirChildren(n *ts.Node) iter.Seq[*ts.Node] {
	return func(yield func(*ts.Node) bool) {
		if n == nil {
			return
		}
		for i, count := uint(0), n.NamedChildCount(); i < count; i++ {
			c := n.NamedChild(i)
			if !c.IsExtra() && !c.IsMissing() && !c.IsError() && !yield(c) {
				return
			}
		}
	}
}

func elixirCall(n *ts.Node) (target *ts.Node, args []*ts.Node, body *ts.Node) {
	target = n.ChildByFieldName("target")
	for c := range elixirChildren(n) {
		switch c.Kind() {
		case "arguments":
			for arg := range elixirChildren(c) {
				args = append(args, arg)
			}
		case "do_block":
			body = c
		}
	}
	return
}

func (e elixirScanner) keyword(n *ts.Node, key string) *ts.Node {
	if n == nil || n.Kind() != "keywords" {
		return nil
	}
	for pair := range elixirChildren(n) {
		if strings.TrimSpace(e.text(pair.ChildByFieldName("key"))) == key+":" {
			return pair.ChildByFieldName("value")
		}
	}
	return nil
}

func (e elixirScanner) operator(n *ts.Node) string {
	if n == nil || (n.Kind() != "binary_operator" && n.Kind() != "unary_operator") {
		return ""
	}
	return e.text(n.ChildByFieldName("operator"))
}

func (e elixirScanner) aliasText(n *ts.Node) string {
	return strings.Join(strings.Fields(e.text(n)), "")
}

func (e elixirScanner) moduleName(n *ts.Node) string {
	if n == nil || n.HasError() {
		return ""
	}
	switch n.Kind() {
	case "identifier":
		if e.text(n) == "__MODULE__" {
			return e.owner
		}
	case "alias":
		name := e.aliasText(n)
		if absolute, ok := strings.CutPrefix(name, "Elixir."); ok {
			return absolute
		}
		first, _, _ := strings.Cut(name, ".")
		if a, ok := e.aliases.lookup(first); ok {
			if a.module == ambiguous {
				return ""
			}
			return a.name + name[len(first):]
		}
		return name
	case "dot":
		left, right := n.ChildByFieldName("left"), n.ChildByFieldName("right")
		if e.text(left) == "__MODULE__" && right != nil && right.Kind() == "alias" && e.owner != "" {
			return e.owner + "." + e.aliasText(right)
		}
	}
	return ""
}

func (e elixirScanner) moduleRef(n *ts.Node) string {
	name := e.moduleName(n)
	if name != "" {
		if n.Kind() == "alias" {
			e.completion(n, "")
		}
		e.reference(n, binding{module: qualified, name: name})
	}
	return name
}

func (e elixirScanner) directive(kind string, args []*ts.Node) {
	if len(args) == 0 {
		return
	}
	path := args[0]
	as := e.keyword(args[len(args)-1], "as")
	if kind == "alias" && path.Kind() == "dot" && as == nil {
		right := path.ChildByFieldName("right")
		if right != nil && right.Kind() == "tuple" {
			prefix := e.moduleName(path.ChildByFieldName("left"))
			for item := range elixirChildren(right) {
				if item.Kind() == "alias" {
					name := e.aliasText(item)
					short := name[strings.LastIndexByte(name, '.')+1:]
					if prefix == "" {
						e.aliases.put(short, binding{module: ambiguous})
						continue
					}
					to := binding{module: qualified, name: prefix + "." + name}
					e.reference(item, to)
					e.aliases.put(short, to)
				}
			}
			return
		}
	}
	name := e.moduleRef(path)
	if kind != "alias" && (kind != "require" || as == nil) {
		return
	}
	short := name[strings.LastIndexByte(name, '.')+1:]
	if as != nil {
		if as.Kind() != "alias" {
			return
		}
		short = e.aliasText(as)
	}
	if short == "" || strings.Contains(short, ".") {
		return
	}
	if name == "" {
		e.aliases.put(short, binding{module: ambiguous})
		return
	}
	to := binding{module: qualified, name: name}
	e.aliases.put(short, to)
	e.reference(as, to)
}

// Only a direct defmodule or def/defp in a source or module body declares a
// module or function. Calls in quoted syntax and other macro bodies do not.
func (e elixirScanner) statements(n *ts.Node) {
	var signatures map[string]*elixirSignature
	if e.owner != "" {
		signatures = make(map[string]*elixirSignature)
	}
	// Module-level expressions execute before local functions are available.
	outside := e
	outside.functions = nil
	statement := func(stmt *ts.Node) {
		if stmt.Kind() == "call" {
			target := stmt.ChildByFieldName("target")
			if target != nil && target.Kind() == "identifier" {
				switch name := e.text(target); name {
				case "defmodule":
					e.declareModule(stmt)
					return
				case "def", "defp":
					if signatures != nil {
						e.declareFunction(stmt, name == "defp", signatures)
					}
					return
				}
			}
		}
		outside.expr(stmt)
	}
	if n.Kind() == "source" || n.Kind() == "do_block" || n.Kind() == "block" {
		for stmt := range elixirChildren(n) {
			statement(stmt)
		}
	} else {
		statement(n)
	}
	for _, sig := range signatures {
		e.publish(sig)
	}
}

func (e elixirScanner) declareModule(n *ts.Node) {
	_, args, body := elixirCall(n)
	if len(args) == 0 || args[0].HasError() {
		return
	}
	if body == nil {
		body = e.keyword(args[len(args)-1], "do")
		if body == nil {
			return
		}
	}
	id := args[0]
	name := ""
	if id.Kind() == "alias" {
		raw := e.aliasText(id)
		if absolute, ok := strings.CutPrefix(raw, "Elixir."); ok {
			name = absolute
		} else if e.owner == "" {
			name = raw
		} else {
			name = e.owner + "." + raw
			first, _, _ := strings.Cut(raw, ".")
			e.aliases.put(first, binding{module: qualified, name: e.owner + "." + first})
		}
	} else if id.Kind() == "dot" {
		name = e.moduleName(id)
	}
	if name == "" {
		return
	}
	e.defineKey(id, e.top, 2, "\x00"+name, name)
	inner := e.child()
	inner.owner, inner.functions = name, &scope{}
	inner.statements(body)
}

type elixirSignature struct {
	name                       string
	target                     binding
	arity, defaults            int
	private, hasBody, conflict bool
}

func elixirKey(name string, arity int) string {
	return name + "/" + strconv.Itoa(arity)
}

func (e elixirScanner) splitGuard(n *ts.Node) (*ts.Node, *ts.Node) {
	if e.operator(n) == "when" {
		return n.ChildByFieldName("left"), n.ChildByFieldName("right")
	}
	return n, nil
}

func (e elixirScanner) declareFunction(n *ts.Node, private bool, signatures map[string]*elixirSignature) {
	_, args, body := elixirCall(n)
	if len(args) == 0 || args[0].HasError() {
		return
	}
	head, guard := e.splitGuard(args[0])
	if head == nil {
		return
	}
	if body == nil {
		body = e.keyword(args[len(args)-1], "do")
	}
	id := head
	var params []*ts.Node
	if head.Kind() == "call" {
		id, params, _ = elixirCall(head)
		// In "def f x, do: x" the keyword belongs to the inner call.
		if body == nil && len(params) > 0 {
			if body = e.keyword(params[len(params)-1], "do"); body != nil {
				params = params[:len(params)-1]
			}
		}
	}
	if id == nil || id.Kind() != "identifier" || len(params) > 255 {
		return
	}
	name := e.text(id)
	key := elixirKey(name, len(params))
	sig := signatures[key]
	if sig == nil {
		sig = &elixirSignature{name: name, target: binding{span: e.span(id)}, arity: len(params), private: private}
		signatures[key] = sig
	}
	if body != nil {
		e.addMember(e.owner, symbol{name, 12, e.span(id)})
	}
	sig.conflict = sig.conflict || sig.private != private
	sig.hasBody = sig.hasBody || body != nil
	e.reference(id, sig.target)
	inner := e.child()
	inner.vars = &scope{}
	defaults := 0
	for i, p := range params {
		if e.operator(p) == `\\` {
			defaults++
			params[i] = p.ChildByFieldName("left")
			inner.expr(p.ChildByFieldName("right"))
		}
	}
	sig.defaults = max(sig.defaults, defaults)
	inner.bindPattern(params...)
	inner.expr(guard)
	inner.expr(body)
}

// Clauses of f/n share the first declaration, including a separate head with
// defaults. Overlap between a default wrapper and another function is unsafe.
func (e elixirScanner) publish(sig *elixirSignature) {
	if !sig.hasBody {
		return
	}
	for arity := sig.arity - sig.defaults; arity <= sig.arity; arity++ {
		key := elixirKey(sig.name, arity)
		to := sig.target
		if _, exists := e.functions.names[key]; exists || sig.conflict {
			to = binding{module: ambiguous}
		}
		e.functions.put(key, to)
		if !sig.private || to.module == ambiguous {
			e.exports[e.owner+"\x00"+key] = to
		}
	}
}
