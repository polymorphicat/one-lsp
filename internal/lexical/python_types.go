package lexical

import (
	"slices"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	ts "github.com/tree-sitter/go-tree-sitter"
)

// These facts are local to one source version. Receiver and callee bindings
// remain symbolic until the session follows their actual imports.
type pyFile struct {
	externalNames [8]uint64
	paths         map[protocol.Range]pyPath
	reaching      map[protocol.Range][]protocol.Range
	localBindings []protocol.Range
	choices       map[protocol.Range][]pyPath
	unions        map[protocol.Range][]binding
	primary       map[protocol.Range]binding // primary export keyed by fallback import token
	stars         []pyStar
	all           *pyExports
	classes       map[protocol.Range]pyClass
	returns       map[protocol.Range]binding
	signatures    map[protocol.Range]pySignature
	locals        map[protocol.Range]pyLocal
	literals      []pyLiteral
	conflicts     []pyConflict
}

type pySignature struct {
	class  string // nonempty only for a generated dataclass initializer
	params []pyParam
	closed bool // a plain dataclass with no dynamic or inherited members
}

type pyParam struct {
	name string
	pyHint
	span protocol.Range
}

type pyLocal struct {
	owner    binding
	optional bool
	self     bool
	narrowed []protocol.Range
}

type pyLiteral struct {
	callee, span  protocol.Range
	index         int
	keyword, kind string
}

const pythonMember = "\x00python-member"

func newPythonFile() *pyFile {
	return &pyFile{
		signatures: map[protocol.Range]pySignature{}, locals: map[protocol.Range]pyLocal{},
		classes: map[protocol.Range]pyClass{}, returns: map[protocol.Range]binding{},
	}
}

func (b *builder) pythonSignature(n *ts.Node, s *scope) {
	_, method := s.names[pyClassScope]
	if s != b.top && !method || n.HasError() {
		return
	}
	id := n.ChildByFieldName("name")
	if id == nil {
		return
	}
	if n.Kind() == "class_definition" {
		if b.pyDataclass(n, s) {
			b.pyFields(n, id)
		}
		return
	}
	var sig pySignature
	args := n.ChildByFieldName("parameters")
	if args == nil || args.NamedChildCount() > 128 {
		return
	}
	if p := n.Parent(); p.Kind() == "decorated_definition" {
		if !method || p.NamedChildCount() != 2 {
			return
		}
		switch b.text(p.NamedChild(0)) {
		case "@classmethod", "@staticmethod":
		default:
			return
		}
	}
	hasType := false
	for i := uint(0); i < args.NamedChildCount(); i++ {
		arg := args.NamedChild(i)
		if arg.IsExtra() {
			continue
		}
		name := pyParameter(arg)
		if name == nil {
			return
		}
		typ := arg.ChildByFieldName("type")
		if typ != nil && typ.EndByte()-typ.StartByte() > 256 {
			return
		}
		hint := b.pyHint(typ, s)
		hasType = hasType || hint.kinds != 0
		sig.params = append(sig.params, pyParam{name: b.text(name), pyHint: hint})
	}
	if !hasType {
		return
	}
	b.py.signatures[b.span(id)] = sig
}

func (b *builder) pyFields(n, id *ts.Node) {
	sig := pySignature{class: b.text(id), closed: true}
	body := n.ChildByFieldName("body")
	if body == nil || body.NamedChildCount() > 256 {
		return
	}
	for i := uint(0); i < body.NamedChildCount(); i++ {
		child := body.NamedChild(i)
		if child.IsExtra() || child.Kind() == "pass_statement" {
			continue
		}
		if child.Kind() == "function_definition" && b.text(child.ChildByFieldName("name")) != "__init__" {
			// Method bodies can provide names outside the annotated fields.
			sig.closed = false
			continue
		}
		if child.Kind() != "expression_statement" || child.NamedChildCount() != 1 {
			// Custom __init__, property decorators and dynamic attributes
			// can change both the constructor and the set of fields.
			return
		}
		assign := child.NamedChild(0)
		if assign.Kind() == "string" {
			continue
		}
		left, typ := assign.ChildByFieldName("left"), assign.ChildByFieldName("type")
		if left == nil || left.Kind() != "identifier" || typ == nil || typ.EndByte()-typ.StartByte() > 256 {
			return
		}
		if rhs := assign.ChildByFieldName("right"); rhs != nil && rhs.Kind() == "call" {
			return
		}
		hint := b.pyHint(typ, b.top)
		ann := hint.annotation
		if strings.Contains(ann, "ClassVar") || strings.Contains(ann, "InitVar") || strings.Contains(ann, "KW_ONLY") {
			return
		}
		sig.params = append(sig.params, pyParam{name: b.text(left), pyHint: hint, span: b.span(left)})
	}
	b.py.signatures[b.span(id)] = sig
}

func pyParameter(arg *ts.Node) *ts.Node {
	switch arg.Kind() {
	case "identifier":
		return arg
	case "typed_parameter", "typed_default_parameter", "default_parameter":
		if name := arg.NamedChild(0); name != nil && name.Kind() == "identifier" {
			return name
		}
	}
	return nil
}

func (b *builder) pyDataclass(n *ts.Node, s *scope) bool {
	parent := n.Parent()
	if parent.Kind() != "decorated_definition" || parent.NamedChildCount() != 2 || n.ChildByFieldName("superclasses") != nil {
		return false
	}
	decorator := parent.NamedChild(0).NamedChild(0)
	if decorator == nil {
		return false
	}
	if decorator.Kind() == "call" {
		args := decorator.ChildByFieldName("arguments")
		if args == nil {
			return false
		}
		for i := uint(0); i < args.NamedChildCount(); i++ {
			arg := args.NamedChild(i)
			if arg.Kind() != "keyword_argument" {
				return false
			}
			switch b.text(arg.ChildByFieldName("name")) {
			case "slots", "frozen", "order", "repr", "eq", "unsafe_hash", "weakref_slot", "match_args":
			default:
				return false
			}
		}
		decorator = decorator.ChildByFieldName("function")
	}
	name, attr, qualified := strings.Cut(b.text(decorator), ".")
	t, ok := s.lookup(name)
	if !ok || t.module != "dataclasses" {
		return false
	}
	if qualified {
		return t.name == "*" && attr == "dataclass"
	}
	return t.name == "dataclass"
}

// A single type or a two-way optional union has exactly one class owner.
// Skip unresolved types, other unions and factories.
func (b *builder) pythonLocal(id, typ, value *ts.Node, outer *scope) {
	if b.pyCursor != nil && typ != nil {
		// Quoted forward references and generic origins are useful for
		// completion even if they cannot safely drive diagnostics.
		if owner := b.pyType(typ, outer); owner != (binding{}) {
			b.setPyPath(id, pyPath{root: owner})
		}
	}
	name := b.text(typ)
	if value == nil && (strings.Contains(name, "|") || strings.Contains(name, ",")) {
		if arms := b.pyUnionTypes(typ, outer); len(arms) != 0 {
			if b.py.unions == nil {
				b.py.unions = make(map[protocol.Range][]binding)
			}
			b.py.unions[b.span(id)] = arms
			return
		}
	}
	nullable := false
	if name == "" && value != nil && value.Kind() == "call" {
		name = b.text(value.ChildByFieldName("function"))
	} else if a, c, ok := strings.Cut(name, "|"); ok {
		a, c = strings.TrimSpace(a), strings.TrimSpace(c)
		if a == "None" {
			a, c = c, a
		}
		if c != "None" {
			return
		}
		name, nullable = a, true
	} else if strings.HasSuffix(name, "]") {
		container, elem, _ := strings.Cut(name, "[")
		if binding, ok := outer.lookup(container); !ok || binding.module != "typing" || binding.name != "Optional" {
			return
		}
		name, nullable = strings.TrimSpace(strings.TrimSuffix(elem, "]")), true
	}
	if name == "" {
		return
	}
	owner, ok := b.pyNamedType(name, outer)
	if !ok || owner.name == "*" {
		return
	}
	if typ == nil && owner.module == "copy" && b.pyCopyValue(value, outer) != nil {
		return // Preserve the argument path, as in a direct return of copy.copy(obj).
	}
	if owner.module == pythonStar && outer == b.top {
		owner.span = b.span(id)
	}
	b.py.locals[b.span(id)] = pyLocal{owner: owner, optional: nullable}
}

func (l pyLocal) maybeNone(at protocol.Position) bool {
	return l.optional && !slices.ContainsFunc(l.narrowed, func(r protocol.Range) bool { return r.Contains(at) })
}

func (b *builder) pythonGuard(n *ts.Node, s *scope) {
	cond := n.ChildByFieldName("condition")
	body := n.ChildByFieldName("consequence")
	if cond == nil || body == nil || cond.Kind() != "comparison_operator" || cond.NamedChildCount() != 2 || cond.NamedChild(1).Kind() != "none" {
		return
	}
	id := cond.NamedChild(0)
	if id.Kind() != "identifier" {
		return
	}
	ref, ok := s.names[b.text(id)]
	if !ok {
		return
	}
	local, ok := b.py.locals[ref.span]
	if !ok || !local.optional {
		return
	}
	var narrowed protocol.Range
	switch cond.Child(1).Kind() {
	case "is not":
		narrowed = b.span(body)
	case "is":
		if alt := n.ChildByFieldName("alternative"); alt != nil {
			if alt.Kind() != "else_clause" {
				return
			}
			narrowed = b.span(alt)
		} else {
			if body.NamedChildCount() == 0 {
				return
			}
			last := body.NamedChild(body.NamedChildCount() - 1)
			if last.Kind() != "return_statement" && last.Kind() != "raise_statement" {
				return
			}
			narrowed = protocol.Range{Start: b.span(n).End, End: b.span(n.Parent()).End}
		}
	default:
		return
	}
	local.narrowed = append(local.narrowed, narrowed)
	b.py.locals[ref.span] = local
}

func (b *builder) pythonCall(n *ts.Node) {
	id, args := n.ChildByFieldName("function"), n.ChildByFieldName("arguments")
	if id != nil && id.Kind() == "attribute" {
		id = id.ChildByFieldName("attribute")
	}
	if id == nil || id.Kind() != "identifier" || args == nil || args.NamedChildCount() > 128 || n.HasError() {
		return
	}
	index := 0
	for i := uint(0); i < args.NamedChildCount(); i++ {
		arg := args.NamedChild(i)
		if arg.IsExtra() {
			continue
		}
		if arg.Kind() == "list_splat" || arg.Kind() == "dictionary_splat" {
			return
		}
		keyword := ""
		if arg.Kind() == "keyword_argument" {
			keyword = b.text(arg.ChildByFieldName("name"))
			arg = arg.ChildByFieldName("value")
			if arg == nil {
				return
			}
		}
		kind := b.pyLiteralKind(arg)
		if kind != "" {
			b.py.literals = append(b.py.literals, pyLiteral{b.span(id), b.span(arg), index, keyword, kind})
		}
		index++
	}
}
