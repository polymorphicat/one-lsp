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
	namespace string // single declared namespace, distinct from using directives
	types     map[string]csType
	methods   []csMethod
	values    []csValue
	paths     map[protocol.Position]csPath
	locals    map[protocol.Range]string
	literals  literalArguments
}

type csType struct {
	contract bool
	bases    []string
}

type csMethod struct {
	owner, name, result string
	callSignature
	span                                   protocol.Range
	public, static, extension, unsupported bool
}

const (
	csInstance  = "\x00instance:"
	csExtension = "\x00extension:"
)

func (b *builder) csDeclareType(n *ts.Node, s *scope, owner string) {
	t := csType{contract: n.Kind() == "interface_declaration"}
	for i := uint(0); i < n.NamedChildCount(); i++ {
		c := n.NamedChild(i)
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
	if alias, ok := s.lookup(name); ok && alias.module == qualified {
		return alias.name
	}
	return name
}

func (b *builder) csLocal(n, id *ts.Node, s *scope, prefix string) {
	typ := n.ChildByFieldName("type")
	if n.Kind() == "variable_declarator" {
		typ = n.Parent().ChildByFieldName("type")
		if b.text(typ) == "var" && n.NamedChildCount() == 2 {
			if expr := n.NamedChild(1); expr.Kind() == "object_creation_expression" {
				typ = expr.ChildByFieldName("type")
			} else {
				b.csRemember(id, expr, s, prefix)
			}
		}
	}
	if typ != nil {
		if b.cs.locals == nil {
			b.cs.locals = make(map[protocol.Range]string)
		}
		b.cs.locals[b.span(id)] = b.csTypeName(typ, s)
		if n.Kind() == "variable_declarator" {
			if decl := n.Parent().Parent(); decl != nil && decl.Kind() == "field_declaration" {
				b.csDeclareValue(decl, id, typ, prefix, s, 5)
			}
		}
	}
}

func (b *builder) csDeclareMethod(n, id *ts.Node, prefix string, s *scope) {
	m := csMethod{owner: strings.TrimSuffix(prefix, "."), name: b.text(id), result: b.text(n.ChildByFieldName("returns")), span: b.span(id)}
	// Conditional compilation can cause recovery elsewhere in a dependency.
	// Only rely on complete methods in an ordinary declaration list.
	m.unsupported = n.HasError() || b.partial && !csStableDeclaration(n)
	m.public = b.cs.types[m.owner].contract
	for i := uint(0); i < n.NamedChildCount(); i++ {
		c := n.NamedChild(i)
		switch c.Kind() {
		case "type_parameter_list", "explicit_interface_specifier":
			m.unsupported = true
		case "modifier":
			switch b.text(c) {
			case "static":
				m.static = true
			case "public":
				m.public = true
			case "new", "override", "abstract", "virtual", "partial":
				m.unsupported = true
			}
		case "parameter_list":
			b.csParameters(c, s, &m)
		}
	}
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
			}
		}
		m.names = append(m.names, strings.TrimPrefix(b.text(p.ChildByFieldName("name")), "@"))
		if !csHasDefault(p) {
			m.required = len(m.parameters) + 1
		}
		m.parameters = append(m.parameters, b.csTypeName(p.ChildByFieldName("type"), s))
	}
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
	if prop.Kind() == "generic_name" {
		prop = prop.NamedChild(0)
	}
	name := b.text(prop)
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
	at := idx.lookup(f, name)
	if dep := idx.files[protocol.FilePath(at.URI)]; dep != nil && dep.cs != nil {
		for key, t := range dep.cs.types {
			if dep.exports[key].span == at.Range {
				return key, t
			}
		}
	}
	return "", csType{}
}

func (idx *Index) csResolve(f *file, key string) protocol.Location {
	dot := strings.LastIndexByte(key, '.')
	if dot <= 0 {
		return protocol.Location{}
	}
	owner, name := key[:dot], key[dot+1:]
	root := idx.root(f.dir)
	if root == "" && len(idx.roots) > 0 {
		return protocol.Location{}
	}
	full, t := idx.csOwner(f, owner)
	if full == "" {
		return protocol.Location{}
	}
	// A declared member always has precedence over an extension.
	if loc, unique := idx.memberAt(f, root, full+"."+name, protocol.Location{}); !unique || loc.URI != "" {
		return loc
	}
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
			space := m.owner[:strings.LastIndexByte(m.owner, '.')+1]
			if !slices.Contains(f.spaces, space) {
				continue
			}
			target, _ := idx.csOwner(dep, m.parameters[0])
			rank := 0
			if target == full {
				rank = 2
			} else if target != "" {
				origin := idx.files[protocol.FilePath(idx.lookup(f, owner).URI)]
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

// A file defining a receiver need not mention a called extension. Return
// only the additional spellings to select candidate files in a cold graph.
func (idx *Index) CSharpExtensionTypes(path, name string) []string {
	if len(idx.qualified[csExtension+name]) == 0 {
		return nil
	}
	related := idx.RelatedFiles(path)
	names := map[string]bool{}
	for p, f := range idx.files {
		if f.cs == nil || !related(p) {
			continue
		}
		for _, r := range f.refs {
			if typed, ok := strings.CutPrefix(r.target.name, csInstance); ok {
				if typ, match := strings.CutSuffix(typed, "."+name); match && typ != "" {
					names[lookupName("csharp", typ)] = true
				}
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
