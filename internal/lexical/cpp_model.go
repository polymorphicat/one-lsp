package lexical

import (
	"context"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	"github.com/polymorphicat/one-lsp/internal/syntax"
	ts "github.com/tree-sitter/go-tree-sitter"
)

// This model belongs to a single request. In particular an auto variable
// inferred from a header must not survive an unsaved change to that header.
type cppView struct {
	nativeLookup
	ctx          context.Context
	read         func(string) []byte
	units        map[*file]*cppUnit
	bytes        int
	nodes        int
	incomplete   bool
	hierarchy    bool
	recoverCalls bool
}

type cppUnit struct {
	*file
	src      []byte
	tree     *ts.Tree
	pos      func(int) protocol.Position
	funcs    map[string][]*cppFunction
	inferred map[uintptr]string
	macros   map[string]cppMacro
	bases    map[protocol.Range]protocol.Position
	owners   map[protocol.Range]string
	calls    []*ts.Node
	vars     map[protocol.Range]cppVariable
	locals   map[protocol.Range]protocol.Range
	// Access is lexical and may change several times in one class.
	access  map[uintptr]bool
	records map[string]int
}

type cppVariable struct {
	typ   string
	value *ts.Node
}

type cppFunction struct {
	loc                                               protocol.Location
	record                                            protocol.Range
	overrideKey                                       string
	name, namespace, owner, parameter, result, args   string
	types                                             []string
	constMethod, virtual, classTemplate, declaredOnly bool
	static                                            bool
	unavailable, unsupported                          bool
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
	parsed := src
	recoverSyntax := v.hierarchy || v.recoverCalls
	if recoverSyntax && f.partial {
		q := cppCompletion{nativeLookup: v.nativeLookup, ctx: v.ctx}
		u := &cppUnit{file: f, src: src, pos: syntax.Positions(src)}
		projection := q.projection(u, len(f.imports), v.read)
		projection.remaining = 4<<20 - v.bytes
		parsed = projection.project(u)
		v.bytes = 4<<20 - projection.remaining
	}
	tree, _ := v.parseTree(p, parsed, "cpp", protocol.FilePath(f.uri))
	if tree == nil || v.bytes > 4<<20 || !recoverSyntax && tree.RootNode().HasError() {
		if tree != nil {
			tree.Close()
		}
		v.incomplete = true
		return nil
	}
	u := &cppUnit{
		file: f, src: src, tree: tree, pos: syntax.Positions(src),
		funcs: map[string][]*cppFunction{}, inferred: map[uintptr]string{},
		macros: map[string]cppMacro{}, bases: map[protocol.Range]protocol.Position{}, owners: map[protocol.Range]string{},
		records: map[string]int{}, access: map[uintptr]bool{}, vars: map[protocol.Range]cppVariable{}, locals: map[protocol.Range]protocol.Range{},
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
		// Unknown preprocessor alternatives cannot establish a unique overload.
		skip := (n.Kind() == "preproc_if" || n.Kind() == "preproc_ifdef") && !headerGuard(n, src)
		// Local navigation can use intact classes and calls even when
		// a different declaration needs recovery. Skip damaged subtrees.
		if recoverSyntax && (n.IsError() || n.HasError() && (n.Kind() == "struct_specifier" || n.Kind() == "class_specifier")) {
			skip = true
		}
		if skip {
			if body := n.Parent(); body != nil && body.Kind() == "field_declaration_list" {
				u.access[body.Id()] = false
			}
		} else if n.IsNamed() {
			u.collect(n, v.hierarchy)
		}
		if !skip && cursor.GotoFirstChild() {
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

func (u *cppUnit) collect(n *ts.Node, hierarchy bool) {
	switch n.Kind() {
	case "class_specifier", "struct_specifier":
		id := n.ChildByFieldName("name")
		if id != nil && n.ChildByFieldName("body") != nil {
			if id.Kind() == "template_type" {
				id = id.ChildByFieldName("name")
			}
			if id != nil {
				key := u.enclosingScope(n, true) + u.text(id)
				u.records[key]++
				if hierarchy {
					u.owners[u.span(id)] = key
				}
			}
		}
	case "access_specifier":
		if body := n.Parent(); body != nil && body.Kind() == "field_declaration_list" {
			u.access[body.Id()] = u.text(n) == "public"
		}
	case "function_declarator":
		if fn := u.signature(n); fn != nil {
			if hierarchy && fn.owner != "" && !fn.static && !cppChildKind(n.Parent(), "delete_method_clause") {
				// Calls permit values for const references. Overrides need
				// identical parameter declarators and method qualifiers.
				fn.overrideKey = u.prototypeSignature(n.Parent(), n, fn.name)
				fn.declaredOnly = n.Parent().Kind() == "field_declaration"
			}
			u.funcs[fn.name] = append(u.funcs[fn.name], fn)
		}
	case "call_expression":
		u.calls = append(u.calls, n)
	case "declaration", "parameter_declaration":
		d := n.ChildByFieldName("declarator")
		id, params := declarator(d)
		if id != nil && params == nil {
			typ := u.receiverType(n, d)
			if u.qualifier(n, "const") {
				typ = "const " + typ
			}
			if u.qualifier(n, "volatile") || d.Kind() == "array_declarator" {
				typ = ""
			}
			u.vars[u.span(id)] = cppVariable{typ: typ, value: d.ChildByFieldName("value")}
		}
	case "base_class_clause":
		if hierarchy {
			u.collectBase(n)
		}
	case "preproc_function_def":
		u.forwardMacro(n)
	}
}

func (u *cppUnit) qualifier(n *ts.Node, qualifier string) bool {
	for i := uint(0); i < n.NamedChildCount(); i++ {
		c := n.NamedChild(i)
		if c.Kind() == "type_qualifier" && u.text(c) == qualifier {
			return true
		}
	}
	return false
}

func cppChildKind(n *ts.Node, kind string) bool {
	for i := uint(0); i < n.ChildCount(); i++ {
		if n.Child(i).Kind() == kind {
			return true
		}
	}
	return false
}

func (u *cppUnit) templateParameter(decl *ts.Node) string {
	params := decl.ChildByFieldName("parameters")
	if params == nil || params.NamedChildCount() != 1 || params.NamedChild(0).Kind() != "type_parameter_declaration" {
		return ""
	}
	return u.text(params.NamedChild(0).NamedChild(0))
}

func (u *cppUnit) signature(n *ts.Node) *cppFunction {
	parent := n.Parent()
	if parent == nil || parent.Parent() == nil {
		return nil
	}
	id, args := n.ChildByFieldName("declarator"), n.ChildByFieldName("parameters")
	if id == nil || args == nil || args.NamedChildCount() > 64 || (id.Kind() != "identifier" && id.Kind() != "field_identifier") || args.EndByte()-args.StartByte() > 4096 {
		return nil
	}
	fn := &cppFunction{
		name: u.text(id), loc: protocol.Location{URI: u.uri, Range: u.span(id)},
		args: u.text(args), result: cppDeclaredType(u, parent, n), namespace: u.enclosingNamespace(n),
		unavailable: cppChildKind(parent, "delete_method_clause"),
		unsupported: cppChildKind(n, "ref_qualifier") || u.qualifier(n, "volatile") || cppChildKind(n, "requires_clause"),
	}
	enclosing := parent.Parent()
	if enclosing.Kind() == "template_declaration" {
		fn.parameter = u.templateParameter(enclosing)
		fn.unsupported = fn.unsupported || fn.parameter == "" || cppChildKind(enclosing, "requires_clause")
		enclosing = enclosing.Parent()
	}
	if enclosing == nil {
		return nil
	}
	switch enclosing.Kind() {
	case "field_declaration_list":
		record := enclosing.Parent()
		if record == nil || record.ChildByFieldName("name") == nil {
			return nil
		}
		fn.owner = u.enclosingScope(record, true) + u.text(record.ChildByFieldName("name"))
		fn.static = u.storageClass(parent, "static")
		public, explicit := u.access[enclosing.Id()]
		if !explicit {
			public = record.Kind() != "class_specifier"
		}
		fn.unavailable = fn.unavailable || !public
		fn.record = u.span(record.ChildByFieldName("name"))
		fn.virtual = cppChildKind(parent, "virtual") || cppChildKind(n, "virtual_specifier")
		fn.constMethod = u.qualifier(n, "const")
		if t := record.Parent(); t != nil && t.Kind() == "template_declaration" {
			fn.classTemplate = true
			fn.unsupported = fn.unsupported || fn.parameter != ""
			fn.parameter = u.templateParameter(t)
			fn.unsupported = fn.unsupported || fn.parameter == ""
		}
	case "declaration_list", "preproc_ifdef", "preproc_if", "translation_unit":
	default:
		return nil
	}
	for i := uint(0); i < args.NamedChildCount(); i++ {
		p := args.NamedChild(i)
		if p.IsExtra() {
			continue
		}
		d := p.ChildByFieldName("declarator")
		if p.Kind() != "parameter_declaration" {
			fn.unsupported = true
		}
		typ := u.text(p.ChildByFieldName("type"))
		if d != nil {
			switch d.Kind() {
			case "identifier":
			case "reference_declarator":
				if !u.qualifier(p, "const") || cppChildKind(d, "&&") {
					fn.unsupported = true
				}
			case "pointer_declarator", "abstract_pointer_declarator":
				// A named pointer and an unnamed one have the same signature.
				// Preserve pointee constness but reject more complex declarators.
				if u.qualifier(p, "volatile") || d.NamedChildCount() > 1 || d.NamedChildCount() == 1 && d.NamedChild(0).Kind() != "identifier" {
					fn.unsupported = true
				}
				typ += "*"
				if u.qualifier(p, "const") {
					typ = "const " + typ
				}
			default:
				fn.unsupported = true
			}
		}
		if typ == "void" && args.NamedChildCount() == 1 && d == nil {
			break
		}
		fn.types = append(fn.types, typ)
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
	if target, ok := u.exports[name]; !ok || target.module != "" || target.span != u.span(n.ChildByFieldName("name")) {
		return
	}
	u.macros[name] = cppMacro{target: m[1], arity: len(names)}
}

type cppScope struct {
	lookup   nativeLookup
	optional bool
	local    *cppUnit
	units    []*cppUnit
}

func (v *cppView) scope(f *file) cppScope {
	s := cppScope{lookup: v.nativeLookup}
	for _, h := range v.headers(f) {
		s.optional = s.optional || hasOptionalInclude(h)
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
