package lexical

import (
	"regexp"
	"strings"

	ts "github.com/tree-sitter/go-tree-sitter"
)

const phpOwner = "\x00phpOwner"

type phpType struct {
	bases       []string // traits or extended interfaces
	parent      string
	interfaces  []string
	abstract    bool
	concrete    bool
	members     []phpMemberInfo
	collections map[string]string // native array parameters, by method and position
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

const phpCollection = "[]"

func phpElementType(raw string) string {
	raw = phpNonNull(raw)
	if strings.HasSuffix(raw, "[]") {
		return strings.TrimSuffix(raw, "[]")
	}
	for _, kind := range []string{"array<", "list<", "non-empty-array<", "non-empty-list<"} {
		if strings.HasPrefix(raw, kind) && strings.HasSuffix(raw, ">") {
			return raw[len(kind) : len(raw)-1]
		}
	}
	return ""
}

func phpCollectionDoc(declared, documented string) bool {
	return phpNonNull(declared) == "array" && phpElementType(documented) != ""
}

// Documentation can supply a missing type or the element of a native array.
func (b *builder) phpDeclaredType(n *ts.Node, field, tag string) string {
	declared := b.text(n.ChildByFieldName(field))
	doc := n.PrevNamedSibling()
	if doc != nil && doc.Kind() == "comment" && strings.HasPrefix(b.text(doc), "/**") {
		if m := phpDocResult.FindStringSubmatch(b.text(doc)); m != nil && m[1] == tag && (declared == "" || phpCollectionDoc(declared, m[2])) {
			return m[2]
		}
	}
	return declared
}

func phpResult(raw string, s *scope, ns, class string) string {
	if element := phpElementType(raw); element != "" {
		if typ := phpClass(element, s, ns); typ != "" {
			return phpCollection + typ
		}
	}
	switch strings.ToLower(phpNonNull(raw)) {
	case "self":
		return class
	case "static":
		return "static"
	case "parent":
		base, _ := s.lookup(phpParent)
		return base.name
	}
	return phpClass(raw, s, ns)
}

func (b *builder) phpDeclareType(n *ts.Node, s *scope, class, ns string) {
	if b.php.types == nil {
		b.php.types = make(map[string]*phpType)
	}
	t := &phpType{concrete: n.Kind() == "class_declaration" || n.Kind() == "enum_declaration"}
	b.php.types[class] = t
	s.put(phpOwner, binding{name: class})
	addBases := func(node *ts.Node) {
		for i := uint(0); i < node.NamedChildCount(); i++ {
			c := node.NamedChild(i)
			switch c.Kind() {
			case "name", "qualified_name":
				typ := phpClass(b.text(c), s, ns)
				switch {
				case node.Kind() == "class_interface_clause":
					t.interfaces = append(t.interfaces, typ)
				case node.Kind() == "base_clause" && n.Kind() == "class_declaration":
					t.parent = typ
					s.put(phpParent, binding{name: typ})
				default:
					t.bases = append(t.bases, typ)
				}
			case "use_list":
				// Trait adaptations can rename or exclude methods.
				t.bases = append(t.bases, "")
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
		t.add("name", "", phpPropertyKind, phpAccess{public: true})
	}
	for i := uint(0); i < n.NamedChildCount(); i++ {
		c := n.NamedChild(i)
		switch c.Kind() {
		case "base_clause", "class_interface_clause":
			addBases(c)
		case "abstract_modifier":
			t.abstract = true
			t.concrete = false
		case "primitive_type":
			if n.Kind() == "enum_declaration" {
				t.add("value", "", phpPropertyKind, phpAccess{public: true})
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
			t.add(strings.TrimPrefix(name, "$"), result, phpPropertyKind, access)
		}
	}
}

func (idx *Index) suggestPHP(f *file, b *builder, items *suggestions, load func(string)) {
	l := idx.phpLookup(f, b.file, load)
	l.members = map[*phpType]map[phpStep]phpMemberInfo{}
	q := l.receiver(*b.phpQuery)
	seen := map[string]bool{}
	var visit func(string)
	visit = func(class string) {
		if class == "" || seen[class] {
			return
		}
		seen[class] = true
		t := l.resolve(class)
		if t == nil {
			return
		}
		for _, m := range t.members {
			if !strings.HasPrefix(m.name, items.prefix) {
				continue
			}
			match := l.member(q, phpStep{m.name, m.kind})
			if match.class == class {
				items.add(m.name, class, m.kind)
			}
		}
		for _, base := range t.bases {
			visit(base)
		}
		visit(t.parent)
		if t.abstract {
			for _, iface := range t.interfaces {
				visit(iface)
			}
		}
	}
	visit(q.owner)
}
