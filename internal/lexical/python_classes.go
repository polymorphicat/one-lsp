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
}

// LSP CompletionItemKind values.
const (
	pyMethod    = 2
	pyAttribute = 5
	pyProperty  = 10
)

type pyMember struct {
	name string
	kind int
	typ  binding
}

// A path belongs only to the temporary lexical scopes. Never retain an
// expression's arguments or turn a call into a string to parse a second time.
type pyPath struct {
	root  binding
	steps []string // in reverse order, "()" denotes a call
}

func (b *builder) pyPathAt(id, expr *ts.Node, s *scope) {
	if id == nil {
		return
	}
	var path pyPath
	for expr != nil && len(path.steps) < 16 {
		switch expr.Kind() {
		case "identifier":
			root, ok := s.lookup(b.text(expr))
			if ok {
				path.root = root
				b.setPyPath(id, path)
			}
			return
		case "attribute":
			path.steps = append(path.steps, b.text(expr.ChildByFieldName("attribute")))
			expr = expr.ChildByFieldName("object")
		case "call":
			path.steps = append(path.steps, "()")
			expr = expr.ChildByFieldName("function")
		default:
			return
		}
	}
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
	base, attr, qualified := strings.Cut(name, ".")
	target, ok := s.lookup(base)
	if qualified {
		if target.name != "*" || attr == "" || strings.Contains(attr, ".") {
			return binding{}
		}
		target.name = attr
	} else if !ok && base != "" {
		return binding{name: base}
	}
	return target
}

func (b *builder) pythonClass(n, id *ts.Node, s *scope) {
	body := n.ChildByFieldName("body")
	if body == nil {
		return
	}
	class := pyClass{name: b.text(id)}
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
		kind, static := pyMethod, false
		if child.Kind() == "decorated_definition" {
			for j := uint(0); j+1 < child.NamedChildCount(); j++ {
				switch b.text(child.NamedChild(j)) {
				case "@property", "@cached_property":
					kind = pyProperty
				case "@staticmethod":
					static = true
				}
			}
			child = child.ChildByFieldName("definition")
			if child == nil {
				continue
			}
		}
		switch child.Kind() {
		case "expression_statement":
			b.pyField(&class, child, s, "", nil)
		case "function_definition":
			name := b.text(child.ChildByFieldName("name"))
			class.members = append(class.members, pyMember{name, kind, b.pyType(child.ChildByFieldName("return_type"), s)})
			args := child.ChildByFieldName("parameters")
			if static || args == nil || args.NamedChildCount() == 0 {
				continue
			}
			self := pyParameter(args.NamedChild(0))
			if self == nil {
				continue
			}
			if b.pyCursor != nil {
				b.setPyPath(self, pyPath{root: binding{span: b.span(id)}})
			}
			if name != "__init__" {
				continue
			}
			params := make(map[string]binding)
			for j, end := uint(1), min(args.NamedChildCount(), 128); j < end; j++ {
				arg := args.NamedChild(j)
				if param := pyParameter(arg); param != nil {
					params[b.text(param)] = b.pyType(arg.ChildByFieldName("type"), s)
				}
			}
			if block := child.ChildByFieldName("body"); block != nil {
				for j, end := uint(0), min(block.NamedChildCount(), 512); j < end; j++ {
					b.pyField(&class, block.NamedChild(j), s, b.text(self), params)
				}
			}
		}
	}
	b.py.classes[b.span(id)] = class
}

func (b *builder) pyField(class *pyClass, stmt *ts.Node, s *scope, self string, params map[string]binding) {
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
	if rhs := assign.ChildByFieldName("right"); typ == (binding{}) && rhs != nil {
		switch rhs.Kind() {
		case "identifier":
			typ = params[b.text(rhs)]
		case "call":
			typ = b.pyType(rhs.ChildByFieldName("function"), s)
		}
	}
	class.members = append(class.members, pyMember{b.text(id), pyAttribute, typ})
}
