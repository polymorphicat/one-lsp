package lexical

import (
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	ts "github.com/tree-sitter/go-tree-sitter"
)

// Ordinary classes have an open set of attributes. Keep the declarations we
// can offer for completion separate from the closed dataclass diagnostic model.
type pyClass struct {
	name    string
	bases   []binding
	members []pyMember
	nested  []pyMember // inner classes are separate from outline members
	setup   []pyMember // potential unittest fixture fields, verified during lookup
}

// LSP CompletionItemKind values.
const (
	pyMethod      = 2
	pyNestedClass = 7
	pyAttribute   = 5
	pyProperty    = 10
)

// Ordinary methods bind their receiver on instances, class methods bind on
// both the instance and class, and static methods never bind a receiver.
type pyReceiver uint8

const (
	pyStatic pyReceiver = iota
	pyInstance
	pyClassBound
)

type pyMember struct {
	name     string
	kind     int
	typ      binding
	span     protocol.Range
	receiver pyReceiver
}

// Paths retain only a symbolic root, member names and call boundaries.
// Resolved receivers and argument expressions never enter the disk cache.
type pyPath struct {
	root  binding
	steps []string // in reverse order, "()" denotes a call
}

func (b *builder) pyPathAt(id, expr *ts.Node, s *scope) {
	if id != nil {
		if path := b.pyPathOf(expr, s); path.root != (binding{}) {
			b.setPyPath(id, path)
			if path.root.module == "" && path.root.name != "" {
				if b.pyLate == nil {
					b.pyLate = make(map[protocol.Range]*scope)
				}
				b.pyLate[b.span(id)] = s
			}
		}
	}
}

func (b *builder) pyPathOf(expr *ts.Node, s *scope) pyPath {
	var path pyPath
	for expr != nil && len(path.steps) < 16 {
		switch expr.Kind() {
		case "identifier":
			ref := b.text(expr)
			if narrowed, ok := s.names[pyNarrow+ref]; ok {
				path.root = narrowed
				path.steps = append(path.steps, pyGuardStep)
				return path
			}
			root, ok := s.lookup(ref)
			if len(b.py.stars) != 0 {
				root, ok = b.pyVisible(use{span: b.span(expr), scope: s, name: ref}, root, ok)
			}
			if ok {
				path.root = root
			} else if s != b.top && len(path.steps) != 0 && path.steps[len(path.steps)-1] == "()" {
				if _, class := s.names[pyClassScope]; !class {
					path.root = binding{name: ref}
				}
			}
			return path
		case "attribute":
			if expr.EndByte()-expr.StartByte() <= 256 {
				ref := b.text(expr)
				if narrowed, ok := s.names[pyNarrow+ref]; ok {
					path.root = narrowed
					path.steps = append(path.steps, pyGuardStep)
					return path
				}
				if mod, ok := pyDottedImport(s, ref); ok {
					path.root = mod
					return path
				}
			}
			path.steps = append(path.steps, b.text(expr.ChildByFieldName("attribute")))
			expr = expr.ChildByFieldName("object")
		case "call":
			if value := b.pyCopyValue(expr, s); value != nil {
				path.steps = append(path.steps, pyCopyStep)
				expr = value
				continue
			}
			switch b.text(expr.ChildByFieldName("function")) {
			case "type":
				if base := b.pyEmptySubclass(expr, s); base != nil {
					expr = base
					continue
				}
			case "super":
				args := expr.ChildByFieldName("arguments")
				owner, method := s.names[pyMethodOwner]
				_, shadowed := s.lookup("super")
				if !method || shadowed || args == nil {
					return pyPath{}
				}
				if args.NamedChildCount() == 0 {
					path.root = binding{module: pythonSuper, span: owner.span}
					return path
				}
				if args.NamedChildCount() == 2 && args.NamedChild(0).Kind() == "identifier" {
					name := b.text(args.NamedChild(0))
					cls, found := s.lookup(name)
					_, known := b.py.classes[cls.span]
					if found && cls.module == "" && (cls == owner || known) && b.top.names[name] == cls {
						path.steps = append(path.steps, pySuperStep+name)
						expr = args.NamedChild(1)
						continue
					}
				}
				return pyPath{}
			}
			path.steps = append(path.steps, "()")
			expr = expr.ChildByFieldName("function")
		default:
			return pyPath{}
		}
	}
	return pyPath{}
}

func (b *builder) setPyPath(id *ts.Node, path pyPath) {
	if b.pyPaths == nil {
		b.pyPaths = make(map[protocol.Range]pyPath)
	}
	b.pyPaths[b.span(id)] = path
}

// Resolve annotations at the declaration, including aliased imports. A quoted
// forward reference may only refer to a declaration from this same module.
func (b *builder) pyType(n *ts.Node, s *scope) binding {
	if n == nil || n.EndByte()-n.StartByte() > 256 {
		return binding{}
	}
	name := strings.Trim(b.text(n), "'\"")
	if left, right, union := strings.Cut(name, "|"); union {
		left, right = strings.TrimSpace(left), strings.TrimSpace(right)
		if left == "None" {
			left, right = right, left
		}
		if right != "None" || strings.Contains(left, "|") {
			return binding{}
		}
		name = left
	}
	if container, elem, ok := strings.Cut(name, "["); ok {
		t, _ := s.lookup(container)
		base, member, _ := strings.Cut(container, ".")
		module, _ := s.lookup(base)
		if (t.module == "typing" && t.name == "Optional") || (module.module == "typing" && module.name == "*" && member == "Optional") {
			name = strings.Trim(strings.TrimSuffix(elem, "]"), " '\"")
		} else {
			name = container
		}
	}
	if target, ok := b.pyNamedType(name, s); ok {
		if target.module == pythonStar && s == b.top {
			target.span = b.span(n)
		}
		return target
	}
	if name != "" && !strings.Contains(name, ".") {
		return binding{name: name}
	}
	return binding{}
}

// Keep bare dotted imports tied to their exact module. An assignment to
// the package name in a nested scope invalidates the imported prefix.
func pyDottedImport(s *scope, path string) (binding, bool) {
	mod, ok := s.lookup(path)
	if !ok || mod.module != path || mod.name != "*" {
		return binding{}, false
	}
	base, _, _ := strings.Cut(path, ".")
	if local, ok := s.lookup(base); ok && (local.module != base || local.name != "*") {
		return binding{}, false
	}
	return mod, true
}

func (b *builder) pyNamedType(name string, s *scope) (binding, bool) {
	i := strings.LastIndexByte(name, '.')
	if i == -1 {
		t, found := s.lookup(name)
		return b.pyVisible(use{name: name, scope: s}, t, found)
	}
	base, attr := name[:i], name[i+1:]
	mod, ok := s.lookup(base)
	if strings.Contains(base, ".") {
		mod, ok = pyDottedImport(s, base)
	}
	if !ok || mod.module == "" || attr == "" {
		return binding{}, false
	}
	return b.pyImportedMember(mod, attr, mod.span), true
}

func (b *builder) pythonClass(n, id *ts.Node, s *scope) {
	body := n.ChildByFieldName("body")
	if body == nil {
		return
	}
	class := pyClass{name: b.text(id)}
	var helpers map[string]bool
	if bases := n.ChildByFieldName("superclasses"); bases != nil {
		for i, count := uint(0), min(bases.NamedChildCount(), 16); i < count; i++ {
			base := bases.NamedChild(i)
			if !base.IsExtra() && base.Kind() != "keyword_argument" {
				class.bases = append(class.bases, b.pyType(base, s))
			}
		}
	}
	for i, count := uint(0), min(body.NamedChildCount(), 1024); i < count; i++ {
		child := body.NamedChild(i)
		kind, receiver := pyMethod, pyInstance
		if child.Kind() == "decorated_definition" {
			for j := uint(0); j+1 < child.NamedChildCount(); j++ {
				switch b.text(child.NamedChild(j)) {
				case "@property", "@cached_property":
					kind = pyProperty
				case "@staticmethod":
					receiver = pyStatic
				case "@classmethod":
					receiver = pyClassBound
				}
			}
			child = child.ChildByFieldName("definition")
			if child == nil {
				continue
			}
		}
		switch child.Kind() {
		case "class_definition":
			if name := child.ChildByFieldName("name"); name != nil && child.Parent().Kind() != "decorated_definition" {
				span := b.span(name)
				class.nested = append(class.nested, pyMember{name: b.text(name), kind: pyNestedClass, typ: binding{span: span}, span: span})
			}
		case "expression_statement":
			b.pyField(&class, child, s, "", nil)
		case "function_definition":
			method := child.ChildByFieldName("name")
			if method == nil {
				continue
			}
			name := b.text(method)
			class.members = append(class.members, pyMember{name: name, kind: kind, typ: b.pyType(child.ChildByFieldName("return_type"), s), span: b.span(method), receiver: receiver})
			args := child.ChildByFieldName("parameters")
			if receiver == pyStatic || args == nil || args.NamedChildCount() == 0 {
				continue
			}
			self := pyParameter(args.NamedChild(0))
			if self == nil {
				continue
			}
			b.py.locals[b.span(self)] = pyLocal{owner: binding{span: b.span(id)}, self: true}
			if name == "setUp" && args.NamedChildCount() == 1 && child.Parent().Kind() != "decorated_definition" {
				var fields pyClass
				b.pyInitializerBody(&fields, child, self, s)
				class.setup = fields.members
			}
			if name != "__init__" {
				continue
			}
			params := make(map[string]pyInitParam)
			for j, end := uint(1), min(args.NamedChildCount(), 128); j < end; j++ {
				arg := args.NamedChild(j)
				if param := pyParameter(arg); param != nil {
					params[b.text(param)] = pyInitParam{typ: b.pyType(arg.ChildByFieldName("type"), s), optional: b.text(arg.ChildByFieldName("value")) == "None"}
				}
			}
			if block := child.ChildByFieldName("body"); block != nil {
				for j, end := uint(0), min(block.NamedChildCount(), 512); j < end; j++ {
					stmt := block.NamedChild(j)
					b.pyField(&class, stmt, s, b.text(self), params)
					if helper := b.pyInitializer(stmt, b.text(self)); helper != "" {
						if helpers == nil {
							helpers = make(map[string]bool)
						}
						helpers[helper] = true
					}
				}
			}
		}
	}
	if len(helpers) > 0 {
		b.pyInitializerFields(&class, body, s, helpers)
	}
	// A field assigned twice (including an instance override of a
	// class attribute) cannot be identified by its first alias alone.
	class.discardShadowedAliases()
	b.py.classes[b.span(id)] = class
}

const pythonFieldAlias = "\x00python-field-alias"

func (c *pyClass) discardShadowedAliases() {
	var aliases map[string]int
	for _, m := range c.members {
		if m.typ.module == pythonFieldAlias {
			if aliases == nil {
				aliases = make(map[string]int)
			}
			aliases[m.name] = 0
		}
	}
	if len(aliases) == 0 {
		return
	}
	for _, m := range c.members {
		if _, track := aliases[m.name]; track {
			aliases[m.name]++
		}
	}
	for i, m := range c.members {
		if m.typ.module == pythonFieldAlias && aliases[m.name] > 1 {
			c.members[i].typ = binding{}
		}
	}
}

type pyInitParam struct {
	typ      binding
	optional bool
}

func (b *builder) pyField(class *pyClass, stmt *ts.Node, s *scope, self string, params map[string]pyInitParam) {
	if stmt.Kind() != "expression_statement" || stmt.NamedChildCount() != 1 {
		return
	}
	assign := stmt.NamedChild(0)
	if assign.Kind() != "assignment" {
		return
	}
	id := assign.ChildByFieldName("left")
	if self != "" {
		if id == nil || id.Kind() != "attribute" || b.text(id.ChildByFieldName("object")) != self {
			return
		}
		id = id.ChildByFieldName("attribute")
	}
	if id == nil || id.Kind() != "identifier" {
		return
	}
	typ := b.pyType(assign.ChildByFieldName("type"), s)
	if rhs := pyOptionalValue(assign.ChildByFieldName("right")); typ == (binding{}) && rhs != nil {
		switch rhs.Kind() {
		case "identifier":
			typ = params[b.text(rhs)].typ
			if typ == (binding{}) {
				// Class assignments have a lexical path at the declared
				// name. A local import in __init__ instead records its
				// value separately from the reference to self.field.
				path := id
				if self != "" {
					path = rhs
				}
				typ = binding{module: pythonFieldAlias, span: b.span(path)}
			}
		case "attribute":
			if self == "" {
				typ = binding{module: pythonFieldAlias, span: b.span(id)}
			}
		case "boolean_operator":
			// A common constructor pattern is a nullable dependency with
			// a class fallback. Prefer the declared parameter type if any.
			param := params[b.text(rhs.ChildByFieldName("left"))]
			right := rhs.ChildByFieldName("right")
			if param.optional && b.text(rhs.ChildByFieldName("operator")) == "or" && right != nil && right.Kind() == "call" {
				typ = param.typ
				if typ == (binding{}) {
					typ = b.pyType(right.ChildByFieldName("function"), s)
				}
			}
		case "call":
			typ = b.pyType(rhs.ChildByFieldName("function"), s)
		}
	}
	class.members = append(class.members, pyMember{name: b.text(id), kind: pyAttribute, typ: typ, span: b.span(id)})
}
