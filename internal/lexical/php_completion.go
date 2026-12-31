package lexical

import (
	"regexp"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	ts "github.com/tree-sitter/go-tree-sitter"
)

const phpOwner = "\x00phpOwner"

type phpType struct {
	bases   []string
	members []phpMemberInfo
}

type phpAccess struct {
	public, protected, static bool
}

type phpMemberInfo struct {
	name, result string
	kind         int
	phpAccess
}

func (t *phpType) add(name, result string, kind int, access phpAccess) {
	if name != "" {
		t.members = append(t.members, phpMemberInfo{name, result, kind, access})
	}
}

func (b *builder) phpAccess(n *ts.Node) phpAccess {
	a := phpAccess{public: true}
	for i := uint(0); i < n.NamedChildCount(); i++ {
		child := n.NamedChild(i)
		switch child.Kind() {
		case "visibility_modifier":
			a.public = strings.EqualFold(b.text(child), "public")
			a.protected = strings.EqualFold(b.text(child), "protected")
		case "static_modifier":
			a.static = true
		}
	}
	return a
}

var phpDocResult = regexp.MustCompile(`(?m)^[ \t]*(?:/\*\*|\*)[ \t]*@(?:(?:phpstan|psalm)-)?(return|var)[ \t]+([^ \t\r\n*]+)`)

// A doc type only supplements a missing declaration. Complex shapes and
// multiple classes are left unresolved by phpClass.
func (b *builder) phpDeclaredType(n *ts.Node, field, tag string) string {
	if typ := n.ChildByFieldName(field); typ != nil {
		return b.text(typ)
	}
	doc := n.PrevNamedSibling()
	if doc != nil && doc.Kind() == "comment" && strings.HasPrefix(b.text(doc), "/**") {
		if m := phpDocResult.FindStringSubmatch(b.text(doc)); m != nil && m[1] == tag {
			return m[2]
		}
	}
	return ""
}

func phpResult(raw string, s *scope, ns, class string) string {
	switch strings.ToLower(phpNonNull(raw)) {
	case "self":
		return class
	case "static":
		return "static"
	}
	return phpClass(raw, s, ns)
}

func (b *builder) phpDeclareType(n *ts.Node, s *scope, class, ns string) {
	if b.php.types == nil {
		b.php.types = make(map[string]*phpType)
	}
	t := &phpType{}
	b.php.types[class] = t
	s.put(phpOwner, binding{name: class})
	addBases := func(node *ts.Node) {
		for i := uint(0); i < node.NamedChildCount(); i++ {
			c := node.NamedChild(i)
			if c.Kind() == "name" || c.Kind() == "qualified_name" {
				if typ := phpClass(b.text(c), s, ns); typ != "" {
					t.bases = append(t.bases, typ)
				}
			}
		}
	}
	if body := n.ChildByFieldName("body"); body != nil {
		for i := uint(0); i < body.NamedChildCount(); i++ {
			c := body.NamedChild(i)
			switch c.Kind() {
			case "use_declaration":
				addBases(c)
			case "enum_case":
				t.add(b.text(c.ChildByFieldName("name")), class, 20, phpAccess{public: true, static: true})
			}
		}
	}
	if n.Kind() == "enum_declaration" {
		t.add("name", "", 10, phpAccess{public: true})
	}
	for i := uint(0); i < n.NamedChildCount(); i++ {
		c := n.NamedChild(i)
		switch c.Kind() {
		case "base_clause":
			addBases(c)
		case "primitive_type":
			if n.Kind() == "enum_declaration" {
				t.add("value", "", 10, phpAccess{public: true})
			}
		}
	}
}

func (b *builder) phpProperties(n *ts.Node, s *scope, prefix string) {
	class := strings.TrimSuffix(prefix, ".")
	t := b.php.types[class]
	if t == nil {
		return
	}
	ns := class[:strings.LastIndexByte(class, '.')+1]
	result := phpResult(b.phpDeclaredType(n, "type", "var"), s, ns, class)
	access := b.phpAccess(n)
	for i := uint(0); i < n.NamedChildCount(); i++ {
		c := n.NamedChild(i)
		if c.Kind() == "property_element" && !access.static {
			name := b.text(c.ChildByFieldName("name"))
			t.add(strings.TrimPrefix(name, "$"), result, 10, access)
		}
	}
}

// Record only the expression at the cursor. The temporary scan owns the
// syntax nodes, and no source strings or receiver paths enter the disk index.
type phpRequest struct {
	at           protocol.Position
	class, owner string
	static       bool
	steps        []phpStep
}

type phpStep struct {
	name string
	kind int
}

func (b *builder) phpReceiver(obj, prop *ts.Node, s *scope, prefix string, static bool) {
	q := b.phpQuery
	if q == nil || prop == nil || prop.Kind() != "name" {
		return
	}
	span := b.span(prop)
	if !span.Contains(q.at) && span.End != q.at {
		return
	}
	q.class = ""
	if owner, ok := s.lookup(phpOwner); ok {
		q.class = owner.name
	}
	if ns, ok := s.lookup(phpNamespace); ok {
		prefix = ns.name
	}
	q.static = static
	for depth := 0; obj != nil && depth < 24; depth++ {
		switch obj.Kind() {
		case "variable_name":
			root, ok := s.lookup(b.text(obj))
			if !ok {
				return
			}
			if root.module == qualified {
				q.owner = root.name
			} else {
				q.owner = b.php.locals[root.span].typ
			}
			return
		case "name", "qualified_name", "relative_scope":
			if q.static {
				q.owner = phpResult(b.text(obj), s, prefix, q.class)
				if q.owner == "static" {
					q.owner = q.class
				}
			}
			return
		case "parenthesized_expression":
			obj = obj.NamedChild(0)
		case "object_creation_expression":
			q.owner = phpResult(b.text(obj.NamedChild(0)), s, prefix, q.class)
			return
		case "member_call_expression", "nullsafe_member_call_expression", "member_access_expression", "nullsafe_member_access_expression", "scoped_call_expression":
			id := obj.ChildByFieldName("name")
			if id == nil || id.Kind() != "name" {
				return
			}
			kind := 10
			if obj.ChildByFieldName("arguments") != nil {
				kind = 2
			}
			q.steps = append(q.steps, phpStep{b.text(id), kind})
			if obj.Kind() == "scoped_call_expression" {
				q.static = true
				obj = obj.ChildByFieldName("scope")
			} else {
				obj = obj.ChildByFieldName("object")
			}
		default:
			return
		}
	}
}

func (idx *Index) suggestPHP(f *file, b *builder, items *suggestions, load func(string)) {
	q := b.phpQuery
	root := idx.root(f.dir)
	if q.owner == "" || (root == "" && len(idx.roots) > 0) {
		return
	}
	// Resolve each type once per request, including negative and ambiguous
	// lookups. The bound applies across both inheritance and call chains.
	types := map[string]*phpType{}
	resolve := func(class string) *phpType {
		if t, ok := types[class]; ok {
			return t
		}
		if len(types) >= 32 {
			return nil
		}
		if load != nil {
			load(lookupName("php", class))
		}
		types[class] = nil
		loc, ok := idx.memberAt(f, root, class, protocol.Location{})
		if !ok || loc.URI == "" {
			return nil
		}
		decl := idx.files[protocol.FilePath(loc.URI)]
		if decl == f {
			decl = b.file
		}
		if decl != nil && decl.php != nil {
			types[class] = decl.php.types[class]
		}
		return types[class]
	}
	// A fluent method may revisit the same class. Only prevent cycles within
	// one member lookup, preferring the nearest declaration.
	walk := func(owner string, static bool, match func(string, phpMemberInfo) bool) {
		seen := map[string]bool{}
		var visit func(string) bool
		visit = func(class string) bool {
			if seen[class] {
				return false
			}
			seen[class] = true
			t := resolve(class)
			if t == nil {
				return false
			}
			for _, m := range t.members {
				accessible := m.public || class == q.class || m.protected && owner == q.class
				if m.static == static && accessible && match(class, m) {
					return true
				}
			}
			for _, base := range t.bases {
				if visit(base) {
					return true
				}
			}
			return false
		}
		visit(owner)
	}
	owner, static := q.owner, q.static
	for i := len(q.steps) - 1; i >= 0; i-- {
		step := q.steps[i]
		var result string
		walk(owner, static, func(_ string, m phpMemberInfo) bool {
			if step.kind != m.kind || step.name != m.name {
				return false
			}
			result = m.result
			return true
		})
		if result == "" {
			return
		}
		if result != "static" {
			owner = result
		}
		static = false
	}
	walk(owner, static, func(class string, m phpMemberInfo) bool {
		items.add(m.name, class, m.kind)
		return false
	})
}
