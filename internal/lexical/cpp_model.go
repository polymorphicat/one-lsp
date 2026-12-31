package lexical

import (
	"context"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	"github.com/polymorphicat/one-lsp/internal/syntax"
	ts "github.com/tree-sitter/go-tree-sitter"
)

// This model belongs to a single request. In particular an auto variable
// inferred from a header must not survive an unsaved change to that header.
type cppView struct {
	nativeLookup
	ctx        context.Context
	read       func(string) []byte
	units      map[*file]*cppUnit
	bytes      int
	nodes      int
	incomplete bool
}

type cppUnit struct {
	*file
	src      []byte
	tree     *ts.Tree
	pos      func(int) protocol.Position
	funcs    map[string][]*cppFunction
	inferred map[uintptr]string
	macros   map[string]cppMacro
	bases    map[string]string
	calls    []*ts.Node
	vars     map[protocol.Range]cppVariable
	locals   map[protocol.Range]protocol.Range
}

type cppVariable struct {
	typ   string
	value *ts.Node
}

type cppFunction struct {
	loc                                  protocol.Location
	name, owner, parameter, result, args string
	types                                []string
	constMethod, virtual                 bool
}

type cppMacro struct {
	target string
	arity  int
}

func newCPPView(ctx context.Context, idx *Index, read func(string) []byte) *cppView {
	return &cppView{
		nativeLookup: nativeLookup{Index: idx, edges: map[*file][]*file{}},
		ctx:          ctx, read: read, units: map[*file]*cppUnit{},
	}
}

func (v *cppView) close() {
	for _, u := range v.units {
		u.tree.Close()
	}
}

func cppSource(path string) bool {
	return Language(path) == "cpp" || filepath.Ext(path) == ".h"
}

// Limit both retained syntax and include fanout. A truncated model never
// establishes a unique overload, and cannot authorize an edit.
func (v *cppView) load(f *file) *cppUnit {
	if u := v.units[f]; u != nil {
		return u
	}
	if v.incomplete || len(v.units) >= 96 || v.ctx != nil && v.ctx.Err() != nil {
		v.incomplete = true
		return nil
	}
	src := v.read(protocol.FilePath(f.uri))
	v.bytes += len(src)
	if src == nil || v.bytes > 4<<20 {
		v.incomplete = true
		return nil
	}
	p := ts.NewParser()
	defer p.Close()
	if p.SetLanguage(Grammar("unit.cpp")) != nil {
		v.incomplete = true
		return nil
	}
	tree, _ := v.parseTree(p, src, "cpp", protocol.FilePath(f.uri))
	if tree == nil || tree.RootNode().HasError() {
		if tree != nil {
			tree.Close()
		}
		v.incomplete = true
		return nil
	}
	u := &cppUnit{
		file: f, src: src, tree: tree, pos: syntax.Positions(src),
		funcs: map[string][]*cppFunction{}, inferred: map[uintptr]string{},
		macros: map[string]cppMacro{}, bases: map[string]string{},
		vars: map[protocol.Range]cppVariable{}, locals: map[protocol.Range]protocol.Range{},
	}
	v.units[f] = u
	for _, r := range f.refs {
		if r.target.module == "" {
			u.locals[r.span] = r.target.span
		}
	}
	cursor := tree.Walk()
	defer cursor.Close()
	for {
		v.nodes++
		if v.nodes > 300000 || v.nodes%1024 == 0 && v.ctx != nil && v.ctx.Err() != nil {
			v.incomplete = true
			return nil
		}
		n := cursor.Node()
		if n.IsNamed() {
			u.collect(n)
		}
		if cursor.GotoFirstChild() {
			continue
		}
		for !cursor.GotoNextSibling() {
			if !cursor.GotoParent() {
				return u
			}
		}
	}
}

func (u *cppUnit) text(n *ts.Node) string {
	if n == nil {
		return ""
	}
	return n.Utf8Text(u.src)
}

func (u *cppUnit) span(n *ts.Node) protocol.Range {
	return protocol.Range{Start: u.pos(int(n.StartByte())), End: u.pos(int(n.EndByte()))}
}

func (u *cppUnit) collect(n *ts.Node) {
	switch n.Kind() {
	case "function_declarator":
		if fn := u.signature(n); fn != nil {
			u.funcs[fn.name] = append(u.funcs[fn.name], fn)
		}
	case "call_expression":
		u.calls = append(u.calls, n)
	case "declaration", "parameter_declaration":
		d := n.ChildByFieldName("declarator")
		id, params := declarator(d)
		if id != nil && params == nil {
			typ := u.text(n.ChildByFieldName("type"))
			if d.Kind() == "pointer_declarator" {
				typ += "*"
			}
			u.vars[u.span(id)] = cppVariable{typ: typ, value: d.ChildByFieldName("value")}
		}
	case "base_class_clause":
		// One named base; multiple inheritance needs ambiguity resolution.
		var base string
		for i := uint(0); i < n.NamedChildCount(); i++ {
			child := n.NamedChild(i)
			if child.Kind() == "access_specifier" {
				continue
			}
			if base != "" || child.Kind() != "type_identifier" {
				return
			}
			base = u.text(child)
		}
		u.bases[u.text(n.Parent().ChildByFieldName("name"))] = base
	case "preproc_function_def":
		u.forwardMacro(n)
	}
}

func (u *cppUnit) signature(n *ts.Node) *cppFunction {
	parent := n.Parent()
	if parent == nil || parent.Parent() == nil {
		return nil
	}
	id := n.ChildByFieldName("declarator")
	args := n.ChildByFieldName("parameters")
	if id == nil || args == nil || args.NamedChildCount() > 64 || (id.Kind() != "identifier" && id.Kind() != "field_identifier") {
		return nil
	}
	if args.EndByte()-args.StartByte() > 4096 {
		return nil
	}
	fn := &cppFunction{
		name: u.text(id), loc: protocol.Location{URI: u.uri, Range: u.span(id)},
		args: u.text(args), result: u.text(parent.ChildByFieldName("type")),
	}
	enclosing := parent.Parent()
	if enclosing.Kind() == "template_declaration" {
		t := enclosing.ChildByFieldName("parameters")
		if t == nil || t.NamedChildCount() != 1 || t.NamedChild(0).Kind() != "type_parameter_declaration" {
			return nil
		}
		fn.parameter = u.text(t.NamedChild(0).NamedChild(0))
		enclosing = enclosing.Parent()
	}
	// The common outer include guard does not introduce a C++ scope.
	if enclosing != nil && enclosing.Kind() == "preproc_ifdef" && enclosing.ChildByFieldName("alternative") == nil && enclosing.ChildCount() > 0 && enclosing.Child(0).Kind() == "#ifndef" {
		enclosing = enclosing.Parent()
	}
	if enclosing == nil {
		return nil
	}
	switch enclosing.Kind() {
	case "field_declaration_list":
		fn.owner = u.text(enclosing.Parent().ChildByFieldName("name"))
		for i := uint(0); i < parent.ChildCount(); i++ {
			if parent.Child(i).Kind() == "virtual" {
				fn.virtual = true
			}
		}
		for i := uint(0); i < n.NamedChildCount(); i++ {
			c := n.NamedChild(i)
			if c.Kind() == "type_qualifier" && u.text(c) == "const" {
				fn.constMethod = true
			}
		}
	case "translation_unit":
	default:
		return nil
	}
	for i := uint(0); i < args.NamedChildCount(); i++ {
		p := args.NamedChild(i)
		if p.IsExtra() {
			continue
		}
		if p.Kind() != "parameter_declaration" {
			return nil
		}
		d := p.ChildByFieldName("declarator")
		if d != nil && d.Kind() != "identifier" && d.Kind() != "reference_declarator" {
			return nil
		}
		fn.types = append(fn.types, u.text(p.ChildByFieldName("type")))
	}
	return fn
}

// A forwarding macro preserves arity and argument order. Never emulate
// token pasting, stringification or expression evaluation with substitution.
var cppForward = regexp.MustCompile(`^\s*([a-zA-Z_]\w*)\s*\(([^()]*)\)\s*$`)

func (u *cppUnit) forwardMacro(n *ts.Node) {
	m := cppForward.FindStringSubmatch(u.text(n.ChildByFieldName("value")))
	params := n.ChildByFieldName("parameters")
	if m == nil || params == nil {
		return
	}
	var names []string
	for i := uint(0); i < params.NamedChildCount(); i++ {
		names = append(names, u.text(params.NamedChild(i)))
	}
	if strings.Join(names, ",") != strings.Join(strings.Fields(m[2]), "") {
		return
	}
	name := u.text(n.ChildByFieldName("name"))
	if u.exports[name].module != "" {
		return
	}
	u.macros[name] = cppMacro{target: m[1], arity: len(names)}
}

type cppScope struct {
	local *cppUnit
	units []*cppUnit
}

func (v *cppView) scope(f *file) cppScope {
	var s cppScope
	for _, h := range v.headers(f) {
		u := v.load(h)
		if u == nil {
			return cppScope{}
		}
		if h == f {
			s.local = u
		}
		s.units = append(s.units, u)
	}
	return s
}

func (s cppScope) functions(owner, name string) []*cppFunction {
	var out []*cppFunction
	for _, u := range s.units {
		for _, fn := range u.funcs[name] {
			if fn.owner == owner {
				out = append(out, fn)
			}
		}
	}
	return out
}

func (s cppScope) macro(name string) (cppMacro, bool) {
	var found cppMacro
	for _, u := range s.units {
		if m, ok := u.macros[name]; ok {
			if found.target != "" {
				return cppMacro{}, false
			}
			found = m
		}
	}
	return found, found.target != ""
}

func (s cppScope) overrides(fn, base *cppFunction) bool {
	if fn.owner == "" || fn.owner == base.owner || fn.name != base.name || fn.constMethod != base.constMethod || !slices.Equal(fn.types, base.types) {
		return false
	}
	owner := fn.owner
	for i := 0; i < 32; i++ {
		var parent string
		for _, u := range s.units {
			if p := u.bases[owner]; p != "" {
				if parent != "" {
					return false
				}
				parent = p
			}
		}
		if parent == "" {
			return false
		}
		if parent == base.owner {
			return true
		}
		owner = parent
	}
	return false
}
