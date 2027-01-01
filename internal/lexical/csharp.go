package lexical

import (
	"slices"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	ts "github.com/tree-sitter/go-tree-sitter"
)

// Keep receiver types and signatures source-local. The names are resolved
// against the current session when queried, never against a cached workspace.
type csFile struct {
	statics   []string
	namespace string // single declared namespace, distinct from using directives
	types     map[string]csType
	methods   []csMethod
	values    []csValue
	paths     map[protocol.Position]csPath
	sites     map[protocol.Position]csSite
	locals    map[protocol.Range]string
	literals  literalArguments
}

type csType struct {
	abstract   bool
	contract   bool
	partial    bool
	restricted bool
	bases      []string
}

type csMethod struct {
	parameterSpans                            []protocol.Range
	modes                                     string
	requiresTypeArgs                          bool
	owner, name, result                       string
	generic                                   int
	explicit, internal                        bool
	qualification                             string
	virtual, override, abstract, dispatchable bool
	callSignature
	span                                   protocol.Range
	public, static, extension, unsupported bool
}

const (
	csInstance  = "\x00instance:"
	csExtension = "\x00extension:"
	csInferred  = "\x00var:"
	csLabel     = "\x00label:"
	csTypeUse   = "\x00type:"
)

func (b *builder) csDeclareType(n *ts.Node, s *scope, owner string) {
	t := csType{contract: n.Kind() == "interface_declaration"}
	if dot := strings.LastIndexByte(owner, '.'); dot > 0 {
		parent, nested := b.cs.types[owner[:dot]]
		t.restricted = nested && !parent.contract
	}
	for i := uint(0); i < n.NamedChildCount(); i++ {
		c := n.NamedChild(i)
		if c.Kind() == "modifier" {
			switch b.text(c) {
			case "partial":
				t.partial = true
			case "abstract":
				t.abstract = true
			case "public", "internal":
				t.restricted = false
			}
		}
		if c.Kind() != "base_list" {
			continue
		}
		for j := uint(0); j < c.NamedChildCount(); j++ {
			base := c.NamedChild(j)
			if !base.IsExtra() {
				t.bases = append(t.bases, b.csTypeName(base, s))
			}
		}
	}
	b.cs.types[owner] = t
}

func (b *builder) csTypeName(n *ts.Node, s *scope) string {
	name := strings.TrimSuffix(b.text(n), "?")
	if _, ok := s.lookup(csTypeUse + name); ok {
		return ""
	}
	first, rest, nested := strings.Cut(name, ".")
	if alias, ok := s.lookup(first); ok {
		if alias.module == ambiguous {
			return ""
		}
		if alias.module == qualified && !strings.Contains(alias.name, "\x00.") {
			if nested {
				return alias.name + "." + rest
			}
			return alias.name
		}
	}
	return name
}

func (b *builder) csOwnerName(typ *ts.Node, s *scope) string {
	if typ != nil && typ.Kind() == "qualified_name" {
		return b.csOwnerName(typ.ChildByFieldName("qualifier"), s) + "." + b.csOwnerName(typ.ChildByFieldName("name"), s)
	}
	if typ != nil && typ.Kind() == "generic_name" {
		return b.text(typ.NamedChild(0)) + csGenericSuffix(typ.NamedChild(1))
	}
	return b.csTypeName(typ, s)
}

func (b *builder) csLocal(n, id *ts.Node, s *scope, prefix string) {
	typ := n.ChildByFieldName("type")
	if n.Kind() == "variable_declarator" {
		typ = n.Parent().ChildByFieldName("type")
		if b.text(typ) == "var" && n.NamedChildCount() == 2 {
			if expr := n.NamedChild(1); expr.Kind() == "object_creation_expression" {
				declared := expr.ChildByFieldName("type")
				if declared != nil {
					b.reference(typ, binding{module: qualified, name: csTypeUse + strings.TrimSuffix(prefix, ".") + "\x00." + b.csOwnerName(declared, s)})
				}
				typ = declared
			} else {
				b.csRemember(id, expr, s, prefix)
				if path, ok := b.cs.paths[b.span(id).End]; ok {
					at := b.span(typ).Start
					site := b.csSite(at, prefix)
					site.receiver = b.span(id).End
					b.cs.sites[at] = site
					b.reference(typ, binding{module: qualified, name: csInferred + "." + path.hint()})
				}
			}
		}
	}
	if typ != nil {
		if b.cs.locals == nil {
			b.cs.locals = make(map[protocol.Range]string)
		}
		span := b.span(id)
		b.cs.locals[span] = b.csTypeName(typ, s)
		// Resolve declared types in their original lexical owner, including
		// nested classes and files containing more than one namespace.
		site := b.csSite(span.Start, prefix)
		b.cs.sites[span.Start] = site
	}
}

func (b *builder) csDeclareMethod(n, id *ts.Node, prefix string, s *scope) {
	m := csMethod{owner: strings.TrimSuffix(prefix, "."), name: b.text(id), result: b.csTypeName(n.ChildByFieldName("returns"), s), span: b.span(id)}
	// Conditional compilation can cause recovery elsewhere in a dependency.
	// Only rely on complete methods in an ordinary declaration list.
	m.unsupported = n.HasError() || b.partial && !csStableDeclaration(n)
	m.public = b.cs.types[m.owner].contract
	for i := uint(0); i < n.NamedChildCount(); i++ {
		c := n.NamedChild(i)
		switch c.Kind() {
		case "type_parameter_list":
			m.generic = int(c.NamedChildCount())
			params := b.text(n.ChildByFieldName("parameters"))
			for j := uint(0); j < c.NamedChildCount(); j++ {
				id := c.NamedChild(j).ChildByFieldName("name")
				if id != nil && !strings.Contains(params, b.text(id)) {
					m.requiresTypeArgs = true
				}
			}
			m.unsupported = true
		case "explicit_interface_specifier":
			m.explicit = true
			m.qualification = b.csTypeName(c.NamedChild(0), s)
		case "modifier":
			switch b.text(c) {
			case "static":
				m.static = true
			case "public":
				m.public = true
			case "internal":
				m.internal = true
			case "abstract":
				m.abstract = true
			case "virtual":
				m.virtual = true
			case "override":
				m.override = true
			case "new", "partial":
				m.unsupported = true
			}
		case "parameter_list":
			b.csParameters(c, s, &m)
		}
	}
	// A directed navigation edge can be proven in cases where an entire
	// connected group is still unsafe to rename.
	m.dispatchable = !m.unsupported && !m.static && (m.public || m.explicit)
	m.unsupported = m.unsupported || m.virtual || m.override || m.abstract || m.explicit
	b.cs.methods = append(b.cs.methods, m)
	if m.extension {
		// Secondary index by name, shared with namespace membership. The
		// actual overload still requires a unique visible receiver type.
		b.exports[csExtension+m.name] = binding{module: ambiguous}
	}
}

func csStableDeclaration(method *ts.Node) bool {
	for parent := method.Parent(); parent != nil; parent = parent.Parent() {
		switch parent.Kind() {
		case "declaration_list", "compilation_unit":
		case "class_declaration", "struct_declaration", "record_declaration", "interface_declaration", "namespace_declaration":
			if name := parent.ChildByFieldName("name"); name == nil || name.HasError() {
				return false
			}
		default:
			return false
		}
	}
	return true
}

func (b *builder) csParameters(list *ts.Node, s *scope, m *csMethod) {
	var modes []byte
	for j := uint(0); j < list.NamedChildCount(); j++ {
		p := list.NamedChild(j)
		if p.IsExtra() {
			continue
		}
		if p.Kind() != "parameter" {
			m.unsupported = true
			continue
		}
		if len(m.parameters) == 0 && extensionReceiver(p, b.src) {
			m.extension = true
		}
		for k := uint(0); k < p.NamedChildCount(); k++ {
			mod := p.NamedChild(k)
			if mod.Kind() == "modifier" && b.text(mod) != "this" {
				m.unsupported = true
				if mode := csPassMode(b.text(mod)); mode != 0 {
					if modes == nil {
						modes = make([]byte, list.NamedChildCount())
					}
					modes[len(m.parameters)] = mode
				}
			}
		}
		id := p.ChildByFieldName("name")
		if id == nil {
			m.unsupported = true
			continue
		}
		m.names = append(m.names, strings.TrimPrefix(b.text(id), "@"))
		m.parameterSpans = append(m.parameterSpans, b.span(id))
		if !csHasDefault(p) {
			m.required = len(m.parameters) + 1
		}
		m.parameters = append(m.parameters, b.csTypeName(p.ChildByFieldName("type"), s))
	}
	m.modes = string(modes)
}

func csHasDefault(p *ts.Node) bool {
	for i := uint(0); i < p.ChildCount(); i++ {
		if p.Child(i).Kind() == "=" {
			return true
		}
	}
	return false
}

// Preserve an unresolved use for unsupported receivers. A rename must
// not silently skip for example a factory().Method() call.
func (b *builder) csMember(obj, prop *ts.Node, s *scope, prefix string) {
	if prop == nil {
		return
	}
	var suffix string
	if prop.Kind() == "generic_name" {
		args := prop.NamedChild(1)
		b.namespaced(args, s, prefix)
		if parent := prop.Parent(); parent != nil && parent.Parent() != nil && parent.Parent().Kind() != "invocation_expression" {
			suffix = csGenericSuffix(args)
		}
		prop = prop.NamedChild(0)
	}
	if prop == nil {
		return
	}
	at := b.span(prop).Start
	site := b.csSite(at, prefix)
	site.member = true
	if obj != nil {
		site.receiver = b.span(obj).End
	}
	b.cs.sites[at] = site
	name := b.text(prop) + suffix
	typ := ""
	if obj != nil {
		if obj.Kind() != "identifier" {
			b.csRemember(obj, obj, s, prefix)
		}
		switch obj.Kind() {
		case "identifier", "qualified_name", "member_access_expression":
			b.use(prop, s, b.text(obj), name)
			return
		case "this":
			typ = strings.TrimSuffix(prefix, ".")
		case "object_creation_expression":
			typ = b.csTypeName(obj.ChildByFieldName("type"), s)
		}
	}
	b.reference(prop, binding{module: qualified, name: csInstance + typ + "." + name})
}

// Search enclosing namespaces before imported ones. If an inner type
// hides an outer type, don't borrow the missing member from the outer type.
func (idx *Index) csNamespaceMember(f *file, root, name string) (protocol.Location, bool) {
	space := f.cs.namespace
	owner, _, member := strings.Cut(name, ".")
	for depth := 0; space != "" && depth < 32; depth++ {
		loc, unique := idx.memberAt(f, root, space+name, protocol.Location{})
		if !unique || loc.URI != "" {
			return loc, true
		}
		if member {
			for _, dep := range idx.qualified[space+owner] {
				if dep.cs != nil && idx.root(dep.dir) == root {
					return protocol.Location{}, true
				}
			}
		}
		space = space[:strings.LastIndex(strings.TrimSuffix(space, "."), ".")+1]
	}
	return protocol.Location{}, false
}

func (idx *Index) csOwner(f *file, name string) (string, csType) {
	info := idx.csFindOwner(f, "", name)
	return info.key, info.typ
}

func (idx *Index) csExtensionTarget(f *file, info csOwnerInfo, name string, site csSite, args literalArguments) protocol.Location {
	full, t := info.key, info.typ
	root := idx.root(f.dir)
	var best protocol.Location
	score := 0
	for _, dep := range idx.qualified[csExtension+name] {
		if dep.cs == nil || idx.root(dep.dir) != root {
			continue
		}
		for _, m := range dep.cs.methods {
			if m.name != name || !m.extension || !m.public || !m.static || m.unsupported || len(m.parameters) == 0 {
				continue
			}
			if _, ok := site.matches(&m, args, true); !ok {
				continue
			}
			space := m.owner[:strings.LastIndexByte(m.owner, '.')+1]
			if !slices.Contains(f.spaces, space) {
				continue
			}
			target, _ := idx.csOwner(dep, m.parameters[0])
			rank := 0
			if target == full {
				rank = 2
			} else if target != "" {
				origin := idx.files[protocol.FilePath(info.location.URI)]
				for _, base := range t.bases {
					if baseName, _ := idx.csOwner(origin, base); baseName == target {
						rank = 1
					}
				}
			}
			if rank > score {
				best = protocol.Location{URI: dep.uri, Range: m.span}
				score = rank
			} else if rank == score {
				best = protocol.Location{}
			}
		}
	}
	return best
}

func (f *file) csMethodAt(span protocol.Range) *csMethod {
	if f == nil || f.cs == nil {
		return nil
	}
	for i := range f.cs.methods {
		if f.cs.methods[i].span == span {
			return &f.cs.methods[i]
		}
	}
	return nil
}

// The file declaring a competing type may not contain the requested
// member. Include receiver declarations before committing to a target.
func (f *file) csMemberInputs(r ref, names map[string]bool) {
	if strings.HasPrefix(r.target.name, csLabel) {
		if fn, ok := f.csLabelCall(r); ok {
			names[lookupName("csharp", fn.target.name)] = true
			r = fn
		}
	}
	site := f.cs.sites[r.span.Start]
	if !site.member && site.call {
		for _, owner := range f.cs.statics {
			names[lookupName("csharp", owner)] = true
		}
	}
	add := func(name string) {
		leaf := lookupName("csharp", name)
		if leaf != "" && leaf != "var" && leaf != "dynamic" {
			names[leaf] = true
		}
	}
	if typed, ok := strings.CutPrefix(r.target.name, csTypeUse); ok {
		_, name, _ := strings.Cut(typed, "\x00.")
		if first, _, nested := strings.Cut(name, "."); nested {
			add(first)
		}
		return
	}
	if !site.member && !strings.HasPrefix(r.target.name, csInferred) {
		return
	}
	if path, ok := f.cs.paths[site.receiver]; ok {
		add(path.hint())
		for _, step := range path.steps {
			add(step.name)
		}
		return
	}
	key := strings.TrimPrefix(r.target.name, csInstance)
	if dot := strings.LastIndexByte(key, '.'); dot > 0 {
		add(key[:dot])
	}
}

func (idx *Index) CSharpMemberInputs(path, name string) []string {
	related := idx.RelatedFiles(path)
	names := map[string]bool{}
	for p, f := range idx.files {
		if f.cs == nil || !related(p) {
			continue
		}
		for _, r := range f.refs {
			if r.target.module == qualified && lookupName("csharp", r.target.name) == name {
				f.csMemberInputs(r, names)
			}
		}
		for _, m := range f.cs.methods {
			if m.extension && m.name == name && len(m.parameters) > 0 {
				names[lookupName("csharp", m.parameters[0])] = true
			}
		}
	}
	var out []string
	for key := range names {
		out = append(out, key)
	}
	return out
}
